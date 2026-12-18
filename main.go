package main

import (
	"bufio"
	"crypto/tls"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/prometheus/exporter-toolkit/web"
)

const promNamespace = "pbs"
const versionApi = "/api2/json/version"
const datastoreUsageApi = "/api2/json/status/datastore-usage"
const datastoreApi = "/api2/json/admin/datastore"
const nodeApi = "/api2/json/nodes"
const verifyJobsApi = "/api2/json/admin/verify"

// "sync-direction=all" also lists push jobs (PBS >= 3.3); without it PBS
// lists pull jobs only. Older PBS versions reject the unknown parameter
// with 400, which getJobMetrics logs and skips.
const syncJobsApi = "/api2/json/admin/sync?sync-direction=all"
const pruneJobsApi = "/api2/json/admin/prune"
const gcJobsApi = "/api2/json/admin/gc"

// These variables are set in build step
var Version = "v0.0.0-dev.0"
var Commit = "none"
var BuildTime = "unknown"

var (
	tr = &http.Transport{
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
		},
	}
	client = &http.Client{
		Transport: tr,
	}

	// Flags
	endpoint = flag.String("pbs.endpoint", "",
		"Proxmox Backup Server endpoint")
	username = flag.String("pbs.username", "root@pam",
		"Proxmox Backup Server username")
	apitoken = flag.String("pbs.api.token", "",
		"Proxmox Backup Server API token")
	apitokenname = flag.String("pbs.api.token.name", "pbs-exporter",
		"Proxmox Backup Server API token name")
	timeout = flag.String("pbs.timeout", "5s",
		"Proxmox Backup Server timeout")
	writeTimeout = flag.String("pbs.write-timeout", "10s",
		"Maximum duration of a scrape before the metrics response is aborted")
	insecure = flag.String("pbs.insecure", "false",
		"Proxmox Backup Server insecure")
	metricsPath = flag.String("pbs.metrics-path", "/metrics",
		"Path under which to expose metrics")
	listenAddress = flag.String("pbs.listen-address", ":10019",
		"Address on which to expose metrics")
	loglevel = flag.String("pbs.loglevel", "info",
		"Loglevel")
	webConfigFile = flag.String("web.config.file", "",
		"Path to a configuration file that can enable TLS or authentication. See: https://github.com/prometheus/exporter-toolkit/blob/master/docs/web-configuration.md")
	showVersion = flag.Bool("version", false, "Show version and exit")

	// Metrics
	up = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "up"),
		"Was the last query of PBS successful.",
		nil, nil,
	)
	version = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "version"),
		"Version of the PBS installation.",
		[]string{"version", "repoid", "release"}, nil,
	)
	available = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "available"),
		"The available bytes of the underlying storage.",
		[]string{"datastore"}, nil,
	)
	size = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "size"),
		"The size of the underlying storage in bytes.",
		[]string{"datastore"}, nil,
	)
	used = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "used"),
		"The used bytes of the underlying storage.",
		[]string{"datastore"}, nil,
	)
	snapshot_count = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "snapshot_count"),
		"The total number of backups.",
		[]string{"datastore", "namespace"}, nil,
	)
	snapshot_vm_count = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "snapshot_vm_count"),
		"The number of finished backups per VM.",
		[]string{"datastore", "namespace", "backup_type", "vm_id", "vm_name"}, nil,
	)
	snapshot_vm_incomplete_count = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "snapshot_vm_incomplete_count"),
		"The number of backups per VM without a manifest, either still running or damaged.",
		[]string{"datastore", "namespace", "backup_type", "vm_id", "vm_name"}, nil,
	)
	snapshot_vm_last_timestamp = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "snapshot_vm_last_timestamp"),
		"The timestamp of the last finished backup of a VM.",
		[]string{"datastore", "namespace", "backup_type", "vm_id", "vm_name"}, nil,
	)
	snapshot_vm_last_verify = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "snapshot_vm_last_verify"),
		"The verify status of the last finished backup of a VM.",
		[]string{"datastore", "namespace", "backup_type", "vm_id", "vm_name"}, nil,
	)
	snapshot_vm_total_size_bytes = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "snapshot_vm_total_size_bytes"),
		"The total size of the finished backups of a VM, in bytes. PBS deduplicates at the chunk level, so this overstates the actual disk usage.",
		[]string{"datastore", "namespace", "backup_type", "vm_id", "vm_name"}, nil,
	)
	job_running = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "job_running"),
		"Whether the scheduled job is currently running (1) or finished (0). Absent if the job never ran; not exposed for gc jobs.",
		[]string{"type", "id", "datastore"}, nil,
	)
	job_last_run_success = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "job_last_run_success"),
		"Whether the last run of the scheduled job succeeded (1 = OK or warnings, 0 = error or unknown). Absent if the job never ran or is currently running.",
		[]string{"type", "id", "datastore"}, nil,
	)
	job_last_run_start_timestamp_seconds = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "job_last_run_start_timestamp_seconds"),
		"The start time of the last or current run of the scheduled job in unix seconds, parsed from the task upid.",
		[]string{"type", "id", "datastore"}, nil,
	)
	job_last_run_end_timestamp_seconds = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "job_last_run_end_timestamp_seconds"),
		"The end time of the last run of the scheduled job in unix seconds. Absent if the job never ran or is currently running.",
		[]string{"type", "id", "datastore"}, nil,
	)
	job_next_run_timestamp_seconds = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "job_next_run_timestamp_seconds"),
		"The estimated next run of the scheduled job in unix seconds.",
		[]string{"type", "id", "datastore"}, nil,
	)
	subscription_status = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "host_subscription_status"),
		"The subscription status of the host.",
		[]string{"status"}, nil,
	)
	subscription_info = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "host_subscription_info"),
		"The subscription info of the host.",
		[]string{"productname", "status"}, nil,
	)
	subscription_due_timestamp_seconds = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "host_subscription_due_timestamp_seconds"),
		"The subscription next due timestamp (unix seconds) of the host.",
		[]string{"productname"}, nil,
	)
	host_cpu_usage = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "host_cpu_usage"),
		"The CPU usage of the host.",
		nil, nil,
	)
	host_memory_free = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "host_memory_free"),
		"The free memory of the host.",
		nil, nil,
	)
	host_memory_total = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "host_memory_total"),
		"The total memory of the host.",
		nil, nil,
	)
	host_memory_used = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "host_memory_used"),
		"The used memory of the host.",
		nil, nil,
	)
	host_swap_free = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "host_swap_free"),
		"The free swap of the host.",
		nil, nil,
	)
	host_swap_total = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "host_swap_total"),
		"The total swap of the host.",
		nil, nil,
	)
	host_swap_used = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "host_swap_used"),
		"The used swap of the host.",
		nil, nil,
	)
	host_disk_available = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "host_disk_available"),
		"The available disk of the local root disk in bytes.",
		nil, nil,
	)
	host_disk_total = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "host_disk_total"),
		"The total disk of the local root disk in bytes.",
		nil, nil,
	)
	host_disk_used = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "host_disk_used"),
		"The used disk of the local root disk in bytes.",
		nil, nil,
	)
	host_uptime = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "host_uptime"),
		"The uptime of the host.",
		nil, nil,
	)
	host_io_wait = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "host_io_wait"),
		"The io wait of the host.",
		nil, nil,
	)
	host_load1 = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "host_load1"),
		"The load for 1 minute of the host.",
		nil, nil,
	)
	host_load5 = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "host_load5"),
		"The load for 5 minutes of the host.",
		nil, nil,
	)
	host_load15 = prometheus.NewDesc(
		prometheus.BuildFQName(promNamespace, "", "host_load15"),
		"The load for 15 minutes of the host.",
		nil, nil,
	)
)

type VersionResponse struct {
	Data struct {
		Release string `json:"release"`
		Repoid  string `json:"repoid"`
		Version string `json:"version"`
	} `json:"data"`
}

type DatastoreResponse struct {
	Data []struct {
		Avail     int64  `json:"avail"`
		Store     string `json:"store"`
		Total     int64  `json:"total"`
		Used      int64  `json:"used"`
		Namespace string `json:"ns"`
	} `json:"data"`
}

type Datastore struct {
	Avail     int64  `json:"avail"`
	Store     string `json:"store"`
	Total     int64  `json:"total"`
	Used      int64  `json:"used"`
	Namespace string `json:"ns"`
}

type NamespaceResponse struct {
	Data []struct {
		Namespace string `json:"ns"`
	} `json:"data"`
}

type SnapshotResponse struct {
	Data []struct {
		BackupType string `json:"backup-type"`
		BackupID   string `json:"backup-id"`
		BackupTime int64  `json:"backup-time"`
		VMName     string `json:"comment"`
		// Size is set from the manifest; PBS omits it while the backup is
		// still being written (or when the manifest is unreadable).
		Size         *uint64 `json:"size"`
		Verification struct {
			State string `json:"state"`
		} `json:"verification"`
	} `json:"data"`
}

// ScheduledJob is one entry of the admin verify, sync, prune and gc job
// endpoints. PBS omits last-run-state and last-run-endtime while a job is
// running (last-run-upid is still present then) or when it never ran, and
// omits next-run for jobs without a schedule and for disabled prune jobs,
// hence the pointers.
type ScheduledJob struct {
	ID             *string `json:"id"` // gc jobs have no id, the datastore identifies them
	Store          string  `json:"store"`
	LastRunState   *string `json:"last-run-state"`
	LastRunEndtime *int64  `json:"last-run-endtime"`
	NextRun        *int64  `json:"next-run"`
	LastRunUpid    *string `json:"last-run-upid"`
	Upid           *string `json:"upid"` // gc jobs expose the task upid as "upid"
}

type ScheduledJobsResponse struct {
	Data []ScheduledJob `json:"data"`
}

type HostResponse struct {
	Data struct {
		CPU float64 `json:"cpu"`
		Mem struct {
			Free  int64 `json:"free"`
			Total int64 `json:"total"`
			Used  int64 `json:"used"`
		} `json:"memory"`
		Swap struct {
			Free  int64 `json:"free"`
			Total int64 `json:"total"`
			Used  int64 `json:"used"`
		} `json:"swap"`
		Disk struct {
			Avail int64 `json:"avail"`
			Total int64 `json:"total"`
			Used  int64 `json:"used"`
		} `json:"root"`
		Load   []float64 `json:"loadavg"`
		Uptime int64     `json:"uptime"`
		Wait   float64   `json:"wait"`
	} `json:"data"`
}

type Exporter struct {
	endpoint            string
	authorizationHeader string
}

func ReadSecretFile(secretfilename string) string {
	// #nosec G703 -- path comes from operator-set *_FILE env vars (docker secrets), not untrusted input
	file, err := os.Open(filepath.Clean(secretfilename))
	// flag to check the file format
	if err != nil {
		log.Fatal(err)
	}
	// Close the file
	defer func() {
		if err = file.Close(); err != nil {
			log.Fatal(err)
		}
	}()
	// Read the first line
	line := bufio.NewScanner(file)
	line.Scan()
	return line.Text()
}

func NewExporter(endpoint string, username string, apitoken string, apitokenname string) *Exporter {
	return &Exporter{
		endpoint:            endpoint,
		authorizationHeader: "PBSAPIToken=" + username + "!" + apitokenname + ":" + apitoken,
	}
}

func (e *Exporter) Describe(ch chan<- *prometheus.Desc) {
	ch <- up
	ch <- version
	ch <- available
	ch <- size
	ch <- used
	ch <- snapshot_count
	ch <- snapshot_vm_count
	ch <- snapshot_vm_incomplete_count
	ch <- snapshot_vm_last_timestamp
	ch <- snapshot_vm_last_verify
	ch <- snapshot_vm_total_size_bytes
	ch <- job_running
	ch <- job_last_run_success
	ch <- job_last_run_start_timestamp_seconds
	ch <- job_last_run_end_timestamp_seconds
	ch <- job_next_run_timestamp_seconds
	ch <- subscription_info
	ch <- subscription_status
	ch <- subscription_due_timestamp_seconds
	ch <- host_cpu_usage
	ch <- host_memory_free
	ch <- host_memory_total
	ch <- host_memory_used
	ch <- host_swap_free
	ch <- host_swap_total
	ch <- host_swap_used
	ch <- host_disk_available
	ch <- host_disk_total
	ch <- host_disk_used
	ch <- host_uptime
	ch <- host_io_wait
	ch <- host_load1
	ch <- host_load5
	ch <- host_load15
}

func (e *Exporter) Collect(ch chan<- prometheus.Metric) {
	err := e.collectFromAPI(ch)
	if err != nil {
		ch <- prometheus.MustNewConstMetric(
			up, prometheus.GaugeValue, 0,
		)
		log.Println(err)
		return
	}
	ch <- prometheus.MustNewConstMetric(
		up, prometheus.GaugeValue, 1,
	)

}

func (e *Exporter) collectFromAPI(ch chan<- prometheus.Metric) error {

	// get version
	err := e.getVersion(ch)
	if err != nil {
		return err
	}

	// get datastores
	req, err := http.NewRequest("GET", e.endpoint+datastoreUsageApi, nil)
	if err != nil {
		return err
	}

	// add Authorization header
	req.Header.Set("Authorization", e.authorizationHeader)

	// debug
	if *loglevel == "debug" {
		log.Printf("DEBUG: Request URL: %s", req.URL)
		//		log.Printf("DEBUG: Request Header: %s", vmID)
	}

	// make request and show output
	resp, err := client.Do(req)
	if err != nil {
		return err
	}

	body, err := io.ReadAll(resp.Body)
	if err := resp.Body.Close(); err != nil {
		log.Printf("Error closing response body: %v", err)
	}
	if err != nil {
		return err
	}

	// check if status code is 200
	if resp.StatusCode != 200 {
		return fmt.Errorf("ERROR: Status code %d returned from endpoint: %s", resp.StatusCode, e.endpoint)
	}

	// debug
	if *loglevel == "debug" {
		log.Printf("DEBUG: Status code %d returned from endpoint: %s", resp.StatusCode, e.endpoint)
		//log.Printf("DEBUG: Response body: %s", string(body))
	}

	// parse json
	var response DatastoreResponse
	err = json.Unmarshal(body, &response)
	if err != nil {
		return err
	}

	// for each datastore collect metrics
	for _, datastore := range response.Data {
		err := e.getDatastoreMetric(datastore, ch)
		if err != nil {
			return err
		}
	}

	// get node metrics
	err = e.getNodeMetrics(ch)
	if err != nil {
		return err
	}

	// get node subscription metrics
	err = e.getNodeSubscriptionMetrics(ch)
	if err != nil {
		return err
	}

	// get scheduled job metrics; a failing job endpoint (e.g. a 404 for the
	// gc endpoint on PBS older than 3.2) is logged and skipped, so the other
	// metrics are still reported
	e.getJobMetrics(ch)

	return nil
}

func (e *Exporter) getVersion(ch chan<- prometheus.Metric) error {
	// get version
	req, err := http.NewRequest("GET", e.endpoint+versionApi, nil)
	if err != nil {
		return err
	}

	// add Authorization header
	req.Header.Set("Authorization", e.authorizationHeader)

	// debug
	if *loglevel == "debug" {
		log.Printf("DEBUG: Request URL: %s", req.URL)
		//		log.Printf("DEBUG: Request Header: %s", vmID)
	}

	// make request and show output
	resp, err := client.Do(req)
	if err != nil {
		return err
	}

	body, err := io.ReadAll(resp.Body)
	if err := resp.Body.Close(); err != nil {
		log.Printf("Error closing response body: %v", err)
	}
	if err != nil {
		return err
	}

	// debug
	if *loglevel == "debug" {
		log.Printf("DEBUG: Status code %d returned from endpoint: %s", resp.StatusCode, e.endpoint)
		//log.Printf("DEBUG: Response body: %s", string(body))
	}

	// check if status code is 200
	if resp.StatusCode != 200 {
		return fmt.Errorf("ERROR: Status code %d returned from endpoint: %s", resp.StatusCode, e.endpoint)
	}

	// parse json
	var response VersionResponse
	err = json.Unmarshal(body, &response)
	if err != nil {
		return err
	}

	ch <- prometheus.MustNewConstMetric(
		version, prometheus.GaugeValue, 1, response.Data.Version, response.Data.Repoid, response.Data.Release,
	)

	return nil
}

func (e *Exporter) getNodeSubscriptionMetrics(ch chan<- prometheus.Metric) error {
	req, err := http.NewRequest("GET", e.endpoint+nodeApi+"/localhost/subscription", nil)
	if err != nil {
		return err
	}

	// add Authorization header
	req.Header.Set("Authorization", e.authorizationHeader)

	if *loglevel == "debug" {
		log.Printf("DEBUG: Request URL: %s", req.URL)
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	body, err := io.ReadAll(resp.Body)
	if err := resp.Body.Close(); err != nil {
		log.Printf("Error closing response body: %v", err)
	}
	if err != nil {
		return err
	}

	if resp.StatusCode != 200 {
		return fmt.Errorf("ERROR: Status code %d returned from endpoint: %s", resp.StatusCode, e.endpoint)
	}

	if *loglevel == "debug" {
		log.Printf("DEBUG: Status code %d returned from endpoint: %s", resp.StatusCode, e.endpoint)
	}

	var raw struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return err
	}

	// default values
	statusStr := ""
	productName := "unknown"
	dueTs := int64(0)

	if v, ok := raw.Data["status"]; ok && v != nil {
		statusStr = fmt.Sprintf("%v", v)
	}
	if v, ok := raw.Data["productname"]; ok && v != nil {
		productName = fmt.Sprintf("%v", v)
	}
	if v, ok := raw.Data["nextduedate"]; ok && v != nil {
		if s, ok := v.(string); ok {
			t, err := time.Parse("2006-01-02", s)
			if err == nil {
				dueTs = t.Unix()
			}
		}
	}

	ch <- prometheus.MustNewConstMetric(
		subscription_info, prometheus.GaugeValue, 1, productName, statusStr,
	)

	ch <- prometheus.MustNewConstMetric(
		subscription_due_timestamp_seconds, prometheus.GaugeValue, float64(dueTs), productName,
	)

	// Emit a metric for each possible status with 1/0
	statuses := []string{"new", "notfound", "active", "invalid", "expired", "suspended"}
	for _, s := range statuses {
		val := 0.0
		if statusStr == s {
			val = 1.0
		}
		ch <- prometheus.MustNewConstMetric(
			subscription_status, prometheus.GaugeValue, val, s,
		)
	}

	return nil
}

func (e *Exporter) getNodeMetrics(ch chan<- prometheus.Metric) error {
	// NOTE: According to the api documentation, we have to provide the node name (won't work with the node ip),
	// but it seems to work with any name, so we just use "localhost" here.
	// see: https://pbs.proxmox.com/docs/api-viewer/index.html#/nodes/{node}
	req, err := http.NewRequest("GET", e.endpoint+nodeApi+"/localhost/status", nil)
	if err != nil {
		return err
	}

	// add Authorization header
	req.Header.Set("Authorization", e.authorizationHeader)

	// debug
	if *loglevel == "debug" {
		log.Printf("DEBUG: Request URL: %s", req.URL)
		//log.Printf("DEBUG: Request Header: %s", vmID)
	}

	// make request and show output
	resp, err := client.Do(req)
	if err != nil {
		return err
	}

	body, err := io.ReadAll(resp.Body)
	if err := resp.Body.Close(); err != nil {
		log.Printf("Error closing response body: %v", err)
	}
	if err != nil {
		return err
	}

	// check if status code is 200
	if resp.StatusCode != 200 {
		return fmt.Errorf("ERROR: Status code %d returned from endpoint: %s", resp.StatusCode, e.endpoint)
	}

	// debug
	if *loglevel == "debug" {
		log.Printf("DEBUG: Status code %d returned from endpoint: %s", resp.StatusCode, e.endpoint)
		//log.Printf("DEBUG: Response body: %s", string(body))
	}

	// parse json
	var response HostResponse
	err = json.Unmarshal(body, &response)
	if err != nil {
		return err
	}

	// set host metrics
	ch <- prometheus.MustNewConstMetric(
		host_cpu_usage, prometheus.GaugeValue, float64(response.Data.CPU),
	)
	ch <- prometheus.MustNewConstMetric(
		host_memory_free, prometheus.GaugeValue, float64(response.Data.Mem.Free),
	)
	ch <- prometheus.MustNewConstMetric(
		host_memory_total, prometheus.GaugeValue, float64(response.Data.Mem.Total),
	)
	ch <- prometheus.MustNewConstMetric(
		host_memory_used, prometheus.GaugeValue, float64(response.Data.Mem.Used),
	)
	ch <- prometheus.MustNewConstMetric(
		host_swap_free, prometheus.GaugeValue, float64(response.Data.Swap.Free),
	)
	ch <- prometheus.MustNewConstMetric(
		host_swap_total, prometheus.GaugeValue, float64(response.Data.Swap.Total),
	)
	ch <- prometheus.MustNewConstMetric(
		host_swap_used, prometheus.GaugeValue, float64(response.Data.Swap.Used),
	)
	ch <- prometheus.MustNewConstMetric(
		host_disk_available, prometheus.GaugeValue, float64(response.Data.Disk.Avail),
	)
	ch <- prometheus.MustNewConstMetric(
		host_disk_total, prometheus.GaugeValue, float64(response.Data.Disk.Total),
	)
	ch <- prometheus.MustNewConstMetric(
		host_disk_used, prometheus.GaugeValue, float64(response.Data.Disk.Used),
	)
	ch <- prometheus.MustNewConstMetric(
		host_uptime, prometheus.GaugeValue, float64(response.Data.Uptime),
	)
	ch <- prometheus.MustNewConstMetric(
		host_io_wait, prometheus.GaugeValue, float64(response.Data.Wait),
	)
	ch <- prometheus.MustNewConstMetric(
		host_load1, prometheus.GaugeValue, float64(response.Data.Load[0]),
	)
	ch <- prometheus.MustNewConstMetric(
		host_load5, prometheus.GaugeValue, float64(response.Data.Load[1]),
	)
	ch <- prometheus.MustNewConstMetric(
		host_load15, prometheus.GaugeValue, float64(response.Data.Load[2]),
	)

	return nil
}

func (e *Exporter) getDatastoreMetric(datastore Datastore, ch chan<- prometheus.Metric) error {
	// debug
	if *loglevel == "debug" {
		log.Printf("DEBUG: --Store %s", datastore.Store)
		log.Printf("DEBUG: --Avail %d", datastore.Avail)
		log.Printf("DEBUG: --Total %d", datastore.Total)
		log.Printf("DEBUG: --Used %d", datastore.Used)
	}

	// set datastore metrics
	ch <- prometheus.MustNewConstMetric(
		available, prometheus.GaugeValue, float64(datastore.Avail), datastore.Store,
	)
	ch <- prometheus.MustNewConstMetric(
		size, prometheus.GaugeValue, float64(datastore.Total), datastore.Store,
	)
	ch <- prometheus.MustNewConstMetric(
		used, prometheus.GaugeValue, float64(datastore.Used), datastore.Store,
	)

	// get namespaces of datastore
	req, err := http.NewRequest("GET", e.endpoint+datastoreApi+"/"+datastore.Store+"/namespace", nil)
	if err != nil {
		return err
	}

	// add Authorization header
	req.Header.Set("Authorization", e.authorizationHeader)

	// debug
	if *loglevel == "debug" {
		log.Printf("DEBUG: --Request URL: %s", req.URL)
		//log.Printf("DEBUG: --Request Header: %s", vmID)
	}

	// make request and show output
	resp, err := client.Do(req)
	if err != nil {
		return err
	}

	body, err := io.ReadAll(resp.Body)
	if err := resp.Body.Close(); err != nil {
		log.Printf("Error closing response body: %v", err)
	}
	if err != nil {
		return err
	}

	// check if status code is 200
	if resp.StatusCode != 200 {
		if resp.StatusCode == 400 {
			// check if datastore is being deleted
			isBeingDeleted, err := regexp.MatchString("(?i)datastore is being deleted", string(body[:]))
			if err != nil {
				return err
			}
			if isBeingDeleted {
				log.Printf("INFO: Datastore: %s is being deleted, Skip scrape datastore metric", datastore.Store)
				return nil
			}
			isMaintenance, err := regexp.MatchString("(?i)offline maintenance mode", string(body[:]))
			if err != nil {
				return err
			}
			if isMaintenance {
				log.Printf("INFO: Datastore: %s is in maintenance mode, Skip scrape datastore metric", datastore.Store)
				return nil
			}
			isUnmounted, err := regexp.MatchString("(?i)is not mounted", string(body[:]))
			if err != nil {
				return err
			}
			if isUnmounted {
				log.Printf("INFO: Datastore: %s is unmounted, Skip scrape datastore metric", datastore.Store)
				return nil
			}
		}
		return fmt.Errorf("ERROR: --Status code %d returned from endpoint: %s", resp.StatusCode, e.endpoint)
	}

	// debug
	if *loglevel == "debug" {
		log.Printf("DEBUG: --Status code %d returned from endpoint: %s", resp.StatusCode, e.endpoint)
		//log.Printf("DEBUG: Response body: %s", string(body))
	}

	// parse json
	var response NamespaceResponse
	err = json.Unmarshal(body, &response)
	if err != nil {
		return err
	}

	// for each namespace collect metrics
	for _, namespace := range response.Data {
		err := e.getNamespaceMetric(datastore.Store, namespace.Namespace, ch)
		if err != nil {
			return err
		}
	}

	return nil
}

func (e *Exporter) getNamespaceMetric(datastore string, namespace string, ch chan<- prometheus.Metric) error {
	// debug
	if *loglevel == "debug" {
		log.Printf("DEBUG: ----Namespace %s", namespace)
	}

	// get snapshots of datastore
	req, err := http.NewRequest("GET", e.endpoint+datastoreApi+"/"+datastore+"/snapshots?ns="+namespace, nil)
	if err != nil {
		return err
	}

	// add Authorization header
	req.Header.Set("Authorization", e.authorizationHeader)

	// debug
	if *loglevel == "debug" {
		log.Printf("DEBUG: ----Request URL: %s", req.URL)
		//log.Printf("DEBUG: ----Request Header: %s", vmID)
	}

	// make request and show output
	resp, err := client.Do(req)
	if err != nil {
		return err
	}

	body, err := io.ReadAll(resp.Body)
	if err := resp.Body.Close(); err != nil {
		log.Printf("Error closing response body: %v", err)
	}
	if err != nil {
		return err
	}

	// check if status code is 200
	if resp.StatusCode != 200 {
		return fmt.Errorf("ERROR: ----Status code %d returned from endpoint: %s", resp.StatusCode, e.endpoint)
	}

	// debug
	if *loglevel == "debug" {
		log.Printf("DEBUG: ----Status code %d returned from endpoint: %s", resp.StatusCode, e.endpoint)
		//log.Printf("DEBUG: Response body: %s", string(body))
	}

	// parse json
	var response SnapshotResponse
	err = json.Unmarshal(body, &response)
	if err != nil {
		return err
	}

	// set total snapshot metrics
	ch <- prometheus.MustNewConstMetric(
		snapshot_count, prometheus.GaugeValue, float64(len(response.Data)), datastore, namespace,
	)

	// set snapshot metrics per backup group
	for key, g := range aggregateSnapshots(response) {
		ch <- prometheus.MustNewConstMetric(
			snapshot_vm_count, prometheus.GaugeValue, float64(g.count), datastore, namespace, key.backupType, key.backupID, g.name,
		)
		ch <- prometheus.MustNewConstMetric(
			snapshot_vm_incomplete_count, prometheus.GaugeValue, float64(g.incompleteCount), datastore, namespace, key.backupType, key.backupID, g.name,
		)
		// A group without any finished snapshot has no last backup; a zero
		// timestamp would read as a backup from 1970.
		if g.count == 0 {
			continue
		}
		lastVerifyBool := 0
		if g.lastVerify == "ok" {
			lastVerifyBool = 1
		}
		ch <- prometheus.MustNewConstMetric(
			snapshot_vm_last_timestamp, prometheus.GaugeValue, float64(g.lastTimeStamp), datastore, namespace, key.backupType, key.backupID, g.name,
		)
		ch <- prometheus.MustNewConstMetric(
			snapshot_vm_last_verify, prometheus.GaugeValue, float64(lastVerifyBool), datastore, namespace, key.backupType, key.backupID, g.name,
		)
		ch <- prometheus.MustNewConstMetric(
			snapshot_vm_total_size_bytes, prometheus.GaugeValue, float64(g.totalSize), datastore, namespace, key.backupType, key.backupID, g.name,
		)
	}

	return nil
}

// getJobMetrics collects the state of all scheduled jobs (verify, sync,
// prune, gc). A failing endpoint is logged and skipped, so the job types and
// metrics the API token may still see are reported.
func (e *Exporter) getJobMetrics(ch chan<- prometheus.Metric) {
	jobApis := []struct {
		jobType string
		api     string
	}{
		{"verify", verifyJobsApi},
		{"sync", syncJobsApi},
		{"prune", pruneJobsApi},
		{"gc", gcJobsApi},
	}

	for _, jobApi := range jobApis {
		err := e.getJobsMetric(jobApi.jobType, jobApi.api, ch)
		if err != nil {
			log.Printf("ERROR: Failed to collect %s jobs, skip job metric: %s", jobApi.jobType, err)
		}
	}
}

func (e *Exporter) getJobsMetric(jobType string, jobsApi string, ch chan<- prometheus.Metric) error {
	// debug
	if *loglevel == "debug" {
		log.Printf("DEBUG: --Job type %s", jobType)
	}

	req, err := http.NewRequest("GET", e.endpoint+jobsApi, nil)
	if err != nil {
		return err
	}

	// add Authorization header
	req.Header.Set("Authorization", e.authorizationHeader)

	// debug
	if *loglevel == "debug" {
		log.Printf("DEBUG: --Request URL: %s", req.URL)
	}

	// make request and show output
	resp, err := client.Do(req)
	if err != nil {
		return err
	}

	body, err := io.ReadAll(resp.Body)
	if err := resp.Body.Close(); err != nil {
		log.Printf("Error closing response body: %v", err)
	}
	if err != nil {
		return err
	}

	// check if status code is 200
	if resp.StatusCode != 200 {
		return fmt.Errorf("ERROR: --Status code %d returned from endpoint: %s", resp.StatusCode, e.endpoint)
	}

	// parse json
	var response ScheduledJobsResponse
	err = json.Unmarshal(body, &response)
	if err != nil {
		return err
	}

	// for each job collect metrics
	for _, job := range response.Data {
		id := job.Store
		if job.ID != nil {
			id = *job.ID
		}

		// a last-run-upid without an end time means the job is currently
		// running. gc jobs are excluded: they expose their task upid in a
		// separate "upid" field which can also be a stale fallback after the
		// task log was lost, reporting a finished job as running (see README)
		if job.LastRunUpid != nil {
			runningValue := 0.0
			if job.LastRunEndtime == nil {
				runningValue = 1.0
			}
			ch <- prometheus.MustNewConstMetric(
				job_running, prometheus.GaugeValue, runningValue, jobType, id, job.Store,
			)
		}

		// the start time of the last or current run is encoded in the task
		// upid; gc jobs expose it as "upid", the others as "last-run-upid"
		upid := job.LastRunUpid
		if job.Upid != nil {
			upid = job.Upid
		}
		if upid != nil {
			starttime, err := parseUpidStarttime(*upid)
			if err != nil {
				log.Printf("ERROR: Failed to parse upid of %s job %s, skip last run start time: %s", jobType, id, err)
			} else {
				ch <- prometheus.MustNewConstMetric(
					job_last_run_start_timestamp_seconds, prometheus.GaugeValue, float64(starttime), jobType, id, job.Store,
				)
			}
		}

		// the last-run-state is only set once a run finished: "OK" and
		// "WARNINGS: N" count as success, every other state (free-text
		// errors, "unknown") as failed
		if job.LastRunState != nil {
			success := 0.0
			if *job.LastRunState == "OK" || strings.HasPrefix(*job.LastRunState, "WARNINGS: ") {
				success = 1.0
			}
			ch <- prometheus.MustNewConstMetric(
				job_last_run_success, prometheus.GaugeValue, success, jobType, id, job.Store,
			)
		}

		if job.LastRunEndtime != nil {
			ch <- prometheus.MustNewConstMetric(
				job_last_run_end_timestamp_seconds, prometheus.GaugeValue, float64(*job.LastRunEndtime), jobType, id, job.Store,
			)
		}

		if job.NextRun != nil {
			ch <- prometheus.MustNewConstMetric(
				job_next_run_timestamp_seconds, prometheus.GaugeValue, float64(*job.NextRun), jobType, id, job.Store,
			)
		}
	}

	return nil
}

// parseUpidStarttime extracts the task start time (unix seconds) from a PBS
// task upid, whose format is
// UPID:node:pid:pstart:task_id:starttime:worker_type:worker_id:auth_id:
// with the fields encoded as hex (see UPID in proxmox-schema).
func parseUpidStarttime(upid string) (int64, error) {
	fields := strings.Split(upid, ":")
	if len(fields) < 6 {
		return 0, fmt.Errorf("upid %q has %d fields, want at least 6", upid, len(fields))
	}
	starttime, err := strconv.ParseInt(fields[5], 16, 64)
	if err != nil {
		return 0, fmt.Errorf("upid %q has no hex start time in field 6", upid)
	}
	return starttime, nil
}

// A PBS backup group is identified by type and ID together: ct/101 and
// vm/101 are two different guests and must not merge into one series.
type backupGroup struct {
	backupType string
	backupID   string
}

type groupStats struct {
	count           int
	incompleteCount int
	lastTimeStamp   int64
	lastVerify      string
	totalSize       uint64
	name            string
}

// aggregateSnapshots counts the snapshots of each backup group and keeps the
// verify state and comment of its newest finished snapshot. A snapshot
// without a manifest (no size) is still being written or is damaged: it is
// counted separately and never taken as the newest backup, so a hung backup
// cannot make the group look fresh.
func aggregateSnapshots(response SnapshotResponse) map[backupGroup]*groupStats {
	groups := make(map[backupGroup]*groupStats)
	for _, snapshot := range response.Data {
		key := backupGroup{snapshot.BackupType, snapshot.BackupID}
		g, ok := groups[key]
		if !ok {
			g = &groupStats{}
			groups[key] = g
		}
		if snapshot.Size == nil {
			g.incompleteCount++
			continue
		}
		g.count++
		g.totalSize += *snapshot.Size
		if snapshot.BackupTime > g.lastTimeStamp {
			g.lastTimeStamp = snapshot.BackupTime
			g.lastVerify = snapshot.Verification.State
			g.name = snapshot.VMName
		}
	}
	return groups
}

func main() {
	flag.Parse()

	if *showVersion {
		fmt.Printf("PBS Exporter Version: %s, Commit: %s, Build Time: %s\n", Version, Commit, BuildTime)
		os.Exit(0)
	}

	// log build information
	log.Printf("INFO: Starting PBS Exporter %s, commit %s, built at %s", Version, Commit, BuildTime)

	// if env variable is set, it will overwrite defaults or flags
	if os.Getenv("PBS_LOGLEVEL") != "" {
		*loglevel = os.Getenv("PBS_LOGLEVEL")
	}
	if os.Getenv("PBS_ENDPOINT") != "" {
		*endpoint = os.Getenv("PBS_ENDPOINT")
	}
	if os.Getenv("PBS_USERNAME") != "" {
		*username = os.Getenv("PBS_USERNAME")
	} else {
		if os.Getenv("PBS_USERNAME_FILE") != "" {
			*username = ReadSecretFile(os.Getenv("PBS_USERNAME_FILE"))
		}
	}
	if os.Getenv("PBS_API_TOKEN_NAME") != "" {
		*apitokenname = os.Getenv("PBS_API_TOKEN_NAME")
	} else {
		if os.Getenv("PBS_API_TOKEN_NAME_FILE") != "" {
			*apitokenname = ReadSecretFile(os.Getenv("PBS_API_TOKEN_NAME_FILE"))
		}
	}
	if os.Getenv("PBS_API_TOKEN") != "" {
		*apitoken = os.Getenv("PBS_API_TOKEN")
	} else {
		if os.Getenv("PBS_API_TOKEN_FILE") != "" {
			*apitoken = ReadSecretFile(os.Getenv("PBS_API_TOKEN_FILE"))
		}
	}
	if os.Getenv("PBS_TIMEOUT") != "" {
		*timeout = os.Getenv("PBS_TIMEOUT")
	}
	if os.Getenv("PBS_WRITE_TIMEOUT") != "" {
		*writeTimeout = os.Getenv("PBS_WRITE_TIMEOUT")
	}
	if os.Getenv("PBS_INSECURE") != "" {
		*insecure = os.Getenv("PBS_INSECURE")
	}
	if os.Getenv("PBS_METRICS_PATH") != "" {
		*metricsPath = os.Getenv("PBS_METRICS_PATH")
	}
	if os.Getenv("PBS_LISTEN_ADDRESS") != "" {
		*listenAddress = os.Getenv("PBS_LISTEN_ADDRESS")
	}
	if os.Getenv("PBS_WEB_CONFIG_FILE") != "" {
		*webConfigFile = os.Getenv("PBS_WEB_CONFIG_FILE")
	}

	// convert flags
	insecureBool, err := strconv.ParseBool(*insecure)
	if err != nil {
		log.Fatalf("ERROR: Unable to parse insecure: %s", err)
	}

	// set insecure
	if insecureBool {
		// #nosec G402 -- operator opt-in via --pbs.insecure / PBS_INSECURE for self-signed PBS certificates, off by default
		tr.TLSClientConfig.InsecureSkipVerify = true
	}

	// set timeout
	timeoutDuration, err := time.ParseDuration(*timeout)
	if err != nil {
		log.Fatalf("ERROR: Unable to parse timeout: %s", err)
	}
	client.Timeout = timeoutDuration

	// set write timeout of the metrics endpoint
	writeTimeoutDuration, err := time.ParseDuration(*writeTimeout)
	if err != nil {
		log.Fatalf("ERROR: Unable to parse write timeout: %s", err)
	}

	// debug
	if *loglevel == "debug" {
		log.Printf("DEBUG: Using connection endpoint: %s", *endpoint)
		log.Printf("DEBUG: Using connection username: %s", *username)
		log.Printf("DEBUG: Using connection apitoken: %s", *apitoken)
		log.Printf("DEBUG: Using connection apitokenname: %s", *apitokenname)
		log.Printf("DEBUG: Using connection timeout: %s", client.Timeout)
		log.Printf("DEBUG: Using write timeout: %s", writeTimeoutDuration)
		log.Printf("DEBUG: Using connection insecure: %t", tr.TLSClientConfig.InsecureSkipVerify)
		log.Printf("DEBUG: Using metrics path: %s", *metricsPath)
		log.Printf("DEBUG: Using listen address: %s", *listenAddress)
	}

	if *endpoint != "" {
		log.Printf("INFO: Using fix connection endpoint: %s", *endpoint)
	}
	log.Printf("INFO: Listening on: %s", *listenAddress)
	log.Printf("INFO: Metrics path: %s", *metricsPath)

	// start http server
	http.HandleFunc(*metricsPath, func(w http.ResponseWriter, r *http.Request) {
		target := ""

		// if endpoint was not set as flag or env variable, we try to get it from "target" query parameter
		if *endpoint != "" {
			target = *endpoint
		} else {
			target = r.URL.Query().Get("target")
			if target == "" {
				// if target is not set, we use the default
				target = "http://localhost:8007"
			}
		}

		// debug
		if *loglevel == "debug" {
			log.Printf("DEBUG: Using connection endpoint %s", strings.ReplaceAll(strings.ReplaceAll(target, "\n", ""), "\r", ""))
		}

		exporter := NewExporter(target, *username, *apitoken, *apitokenname)

		reg := prometheus.NewRegistry()
		if err := reg.Register(exporter); err != nil {
			log.Printf("ERROR: %s", err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		promhttp.InstrumentMetricHandler(
			prometheus.DefaultRegisterer,
			promhttp.HandlerFor(prometheus.Gatherers{prometheus.DefaultGatherer, reg}, promhttp.HandlerOpts{}),
		).ServeHTTP(w, r)
	})

	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		_, err := w.Write([]byte(`<html>
			<head><title>PBS Exporter</title></head>
			<body>
			<h1>Proxmox Backup Server Exporter</h1>
			<p><a href='` + *metricsPath + `'>Metrics</a></p>
			</body>
			</html>`))
		if err != nil {
			log.Printf("ERROR: Failed to write response: %s", err)
		}
	})

	server := &http.Server{
		Addr:         *listenAddress,
		Handler:      nil,
		ReadTimeout:  time.Second * 10,
		WriteTimeout: writeTimeoutDuration,
	}
	// TLS, client certificates and basic auth come from the exporter-toolkit web configuration file, when given;
	// without one the exporter serves plain HTTP as before.
	listenAddresses := []string{*listenAddress}
	systemdSocket := false
	webFlags := &web.FlagConfig{
		WebListenAddresses: &listenAddresses,
		WebSystemdSocket:   &systemdSocket,
		WebConfigFile:      webConfigFile,
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	log.Fatal(web.ListenAndServe(server, webFlags, logger))
}
