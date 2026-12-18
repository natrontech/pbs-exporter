# Proxmox Backup Server Exporter

[![license](https://img.shields.io/github/license/natrontech/pbs-exporter)](https://github.com/natrontech/pbs-exporter/blob/main/LICENSE)
[![OpenSSF Scorecard](https://api.securityscorecards.dev/projects/github.com/natrontech/pbs-exporter/badge)](https://securityscorecards.dev/viewer/?uri=github.com/natrontech/pbs-exporter)
[![release](https://img.shields.io/github/v/release/natrontech/pbs-exporter)](https://github.com/natrontech/pbs-exporter/releases)
[![go-version](https://img.shields.io/github/go-mod/go-version/natrontech/pbs-exporter)](https://github.com/natrontech/pbs-exporter/blob/main/go.mod)
[![Go Report Card](https://goreportcard.com/badge/github.com/natrontech/pbs-exporter)](https://goreportcard.com/report/github.com/natrontech/pbs-exporter)
[![SLSA 3](https://slsa.dev/images/gh-badge-level3.svg)](https://slsa.dev)

---

Export [Proxmox Backup Server](https://www.proxmox.com/en/proxmox-backup-server/overview) statistics to [Prometheus](https://prometheus.io/).

Metrics are retrieved using the [Proxmox Backup Server API](https://pbs.proxmox.com/docs/api-viewer/index.html).

## Exported Metrics

| Metric                                      | Meaning                                                               | Labels                                                                       |
| ------------------------------------------- | --------------------------------------------------------------------- | ---------------------------------------------------------------------------- |
| pbs_up                                      | Was the last query of Proxmox Backup Server successful?               |                                                                              |
| pbs_version                                 | Version of Proxmox Backup Server                                      | `version`, `repoid`, `release`                                               |
| pbs_available                               | The available bytes of the underlying storage.                        | `datastore`                                                                  |
| pbs_size                                    | The size of the underlying storage in bytes.                          | `datastore`                                                                  |
| pbs_used                                    | The used bytes of the underlying storage.                             | `datastore`                                                                  |
| pbs_snapshot_count                          | The total number of backups.                                          | `datastore`, `namespace`                                                     |
| pbs_snapshot_vm_count                       | The number of finished backups per VM.                                | `datastore`, `namespace`, `backup_type`, `vm_id`, `vm_name`                              |
| pbs_snapshot_vm_incomplete_count            | The number of backups per VM without a manifest (running or damaged). | `datastore`, `namespace`, `backup_type`, `vm_id`, `vm_name`                              |
| pbs_snapshot_vm_last_timestamp              | The timestamp of the last finished backup of a VM.                    | `datastore`, `namespace`, `backup_type`, `vm_id`, `vm_name`                              |
| pbs_snapshot_vm_last_verify                 | The verify status of the last finished backup of a VM.                | `datastore`, `namespace`, `backup_type`, `vm_id`, `vm_name`                              |
| pbs_snapshot_vm_total_size_bytes            | The total size of the finished backups of a VM, in bytes. PBS deduplicates at the chunk level, so this overstates the actual disk usage. | `datastore`, `namespace`, `backup_type`, `vm_id`, `vm_name`                              |
| pbs_job_running                             | Whether the scheduled job is currently running (1) or finished (0). Absent if the job never ran; not exposed for gc jobs. | `type`, `id`, `datastore` |
| pbs_job_last_run_success                    | Whether the last run of the scheduled job succeeded (1 = OK or warnings, 0 = error or unknown). | `type`, `id`, `datastore`                                                             |
| pbs_job_last_run_start_timestamp_seconds    | The start time of the last or current run of the scheduled job in unix seconds, parsed from the task upid. | `type`, `id`, `datastore`                                                        |
| pbs_job_last_run_end_timestamp_seconds      | The end time of the last run of the scheduled job in unix seconds.    | `type`, `id`, `datastore`                                                                |
| pbs_job_next_run_timestamp_seconds          | The estimated next run of the scheduled job in unix seconds.          | `type`, `id`, `datastore`                                                                |
| pbs_host_subscription_due_timestamp_seconds | The subscription due timestamp of the host in seconds.                | `productname`                                                                |
| pbs_host_subscription_info                  | The subscription info of the host.                                    | `productname`, `status`                                                      |
| pbs_host_subscription_status                | Indicates if the subscription is in the state indicated by the label. | `status` = (`active`\|`expired`\|`invalid`\|`new`\|`notfound`\|`superseded`) |
| pbs_host_cpu_usage                          | The CPU usage of the host.                                            |                                                                              |
| pbs_host_memory_free                        | The free memory of the host.                                          |                                                                              |
| pbs_host_memory_total                       | The total memory of the host.                                         |                                                                              |
| pbs_host_memory_used                        | The used memory of the host.                                          |                                                                              |
| pbs_host_swap_free                          | The free swap of the host.                                            |                                                                              |
| pbs_host_swap_total                         | The total swap of the host.                                           |                                                                              |
| pbs_host_swap_used                          | The used swap of the host.                                            |                                                                              |
| pbs_host_disk_available                     | The available disk of the local root disk in bytes.                   |                                                                              |
| pbs_host_disk_total                         | The total disk of the local root disk in bytes.                       |                                                                              |
| pbs_host_disk_used                          | The used disk of the local root disk in bytes.                        |                                                                              |
| pbs_host_uptime                             | The uptime of the host.                                               |                                                                              |
| pbs_host_io_wait                            | The io wait of the host.                                              |                                                                              |
| pbs_host_load1                              | The load for 1 minute of the host.                                    |                                                                              |
| pbs_host_load5                              | The load for 5 minutes of the host.                                   |                                                                              |
| pbs_host_load15                             | The load 15 minutes of the host.                                      |                                                                              |

## Flags / Environment Variables

```bash
$ ./pbs-exporter -help
```

You can use the following flags to configure the exporter. All flags can also be set using environment variables. Environment variables take precedence over flags.

| Flag                 | Environment Variable  | Description                                                                 | Default                                                |
| -------------------- | --------------------- | --------------------------------------------------------------------------- | ------------------------------------------------------ |
| `pbs.loglevel`       | `PBS_LOGLEVEL`        | Log level (debug, info)                                                     | `info`                                                 |
| `pbs.api.token`      | `PBS_API_TOKEN`       | API token to use for authentication                                         |                                                        |
| `pbs.api.token.name` | `PBS_API_TOKEN_NAME`  | Name of the API token to use for authentication                             | `pbs-exporter`                                         |
| `pbs.endpoint`       | `PBS_ENDPOINT`        | Address of the Proxmox Backup Server                                        | `http://localhost:8007` (if no parameter `target` set) |
| `pbs.username`       | `PBS_USERNAME`        | Username to use for authentication                                          | `root@pam`                                             |
| `pbs.timeout`        | `PBS_TIMEOUT`         | Timeout for requests to Proxmox Backup Server                               | `5s`                                                   |
| `pbs.write-timeout`  | `PBS_WRITE_TIMEOUT`   | Maximum duration of a scrape (all requests to PBS)                          | `10s`                                                  |
| `pbs.insecure`       | `PBS_INSECURE`        | Disable TLS certificate verification                                        | `false`                                                |
| `pbs.metrics-path`   | `PBS_METRICS_PATH`    | Path under which to expose metrics                                          | `/metrics`                                             |
| `pbs.listen-address` | `PBS_LISTEN_ADDRESS`  | Address to listen on for web interface and telemetry                        | `:10019`                                               |
| `web.config.file`    | `PBS_WEB_CONFIG_FILE` | Path to a web configuration file enabling TLS or authentication (see below) |                                                        |

### TLS and authentication

The exporter can serve its endpoints over TLS, require client certificates (mutual TLS) and require basic authentication. Set `web.config.file` (or `PBS_WEB_CONFIG_FILE`) to a [Prometheus exporter-toolkit web configuration file](https://github.com/prometheus/exporter-toolkit/blob/master/docs/web-configuration.md). Without it the exporter serves plain HTTP, as before.

Example, TLS with client certificates restricted to one client:

```yaml
tls_server_config:
  cert_file: /etc/pbs-exporter/tls/cert.pem
  key_file: /etc/pbs-exporter/tls/key.pem
  client_auth_type: RequireAndVerifyClientCert
  client_ca_file: /etc/pbs-exporter/tls/client-ca.pem
  client_allowed_sans:
    - prometheus.example.com
```

The certificate and key files are read again on each connection, so a renewed certificate needs no restart.

### Running on PBS (systemd)
The Prometheus-pbs-exporter can also simply be installed on a Proxmox Backup Server instead of spawning an additional Docker container.

```
# Download prometheus-pbs-exporter
mkdir /opt/pbs-exporter
cd /opt/pbs-exporter
wget https://github.com/natrontech/pbs-exporter/releases/download/v0.6.4/pbs-exporter_v0.6.4_linux_amd64.tar.gz
tar xfvz pbs-exporter_v0.6.4_linux_amd64.tar.gz
cp pbs-exporter-linux-amd64 /bin/

# Create a dedicated user for running the prometheus-pbs-exporter
useradd -m pbs-exporter -s /sbin/nologin

# Download systemd unit file
cd /etc/systemd/system
wget https://raw.githubusercontent.com/natrontech/pbs-exporter/refs/heads/main/systemd/prometheus-pbs-exporter.service
systemd daemon-reload

# Create prometheus-pbs-exporter environment file (req. minimum the token)
vi /etc/pbs-exporter.env
# Add the token content and other options if required:
TOKEN=beef-1337-cafe-beef-cafe-1337

# Enable and start the service
systemctl enable prometheus-pbs-exporter.service
systemctl start prometheus-pbs-exporter.service
```

### Docker secrets

If you are using [Docker secrets](https://docs.docker.com/engine/swarm/secrets/), you can use the following environment variables to set the path to the secrets:

| Environment Variable      | Description                     |
| ------------------------- | ------------------------------- |
| `PBS_API_TOKEN_FILE`      | Path to the API token file      |
| `PBS_API_TOKEN_NAME_FILE` | Path to the API token name file |
| `PBS_USERNAME_FILE`       | Path to the username file       |

See an example of how to use Docker secrets with Docker Compose in the [docker-compose-secrets.yaml](docker-compose-secrets.yaml) file.

The variables `PBS_API_TOKEN`, `PBS_API_TOKEN_NAME`, and `PBS_USERNAME` take precedence over the secret files.

## Multiple Proxmox Backup Servers

If you want to monitor multiple Proxmox Backup Servers, you can use the `targets` parameter in the query string. Instead of setting the `pbs.endpoint` flag (or `PBS_ENDPOINT` env), you can use the `target` parameter in the query string to specify the Proxmox Backup Server to monitor. You would then use following URL to scrape metrics: `http://localhost:10019/metrics?target=http://10.10.10.10:8007`.

This is useful if you are using Prometheus and want to monitor multiple Proxmox Backup Servers with one "pbs-exporter" instance.
You find examples for Prometheus static configuration in the [prometheus/static-config](prometheus/static-config) directory.

:warning: **Important**: if `pbs.endpoint` or `PBS_ENDPOINT` is set, the `target` parameter is ignored.

## Node metrics

According to the [api documentation](https://pbs.proxmox.com/docs/api-viewer/index.html#/nodes/{node}), we have to provide a node name (won't work with the node ip), but it seems to work with any name, so we just use "localhost" for the request. This setup is tested with one proxmox backup server host.

## Scheduled jobs

The exporter queries the state of the scheduled verify, sync, prune and garbage collection jobs (`/admin/verify`, `/admin/sync`, `/admin/prune` and `/admin/gc`) and reports it per job with the labels `type` (`verify`\|`sync`\|`prune`\|`gc`), `id` (the job id; for gc jobs, which have no id, the datastore name) and `datastore`.

Sync jobs are queried with `sync-direction=all` so push jobs are included (PBS >= 3.3). PBS versions older than 3.3 reject the unknown parameter with 400; the exporter then logs the error and reports the other job types.

PBS omits `last-run-state` and `last-run-endtime` while a job is running or when it never ran, so `pbs_job_last_run_success` and `pbs_job_last_run_end_timestamp_seconds` are absent in that case. `pbs_job_running` detects a running job from a `last-run-upid` without an end time; it is not exposed for gc jobs, because their `upid` can also be a stale fallback after the task log was lost (which would report a finished job as running). `next-run` is absent for jobs without a schedule and for disabled prune jobs.

`pbs_job_last_run_start_timestamp_seconds` is parsed from the hex start time inside the task upid (`UPID:node:pid:pstart:task_id:starttime:worker_type:worker_id:auth_id:`) and is exposed whenever a upid is present, including running jobs. For gc jobs it comes from the `upid` field, which may be the `.gc-status` fallback, so treat it as the start of the last known run. A malformed upid is logged and its series skipped.

A `last-run-state` of `OK` or `WARNINGS: N` counts as successful; any other value (free-text errors, `unknown`) is reported as `pbs_job_last_run_success 0`.

If one of the job endpoints fails (for example a 404 for the gc endpoint on PBS versions older than 3.2, which do not have it), the exporter logs the error and still reports the other job types and metrics.

### Required privileges

| Endpoint        | Minimum privilege on `/datastore/{store}`                           |
| --------------- | -------------------------------------------------------------------- |
| `/admin/verify` | Datastore.Audit (or Datastore.Verify)                                |
| `/admin/sync`   | Datastore.Audit on the job's local datastore                         |
| `/admin/prune`  | Datastore.Audit (or Datastore.Modify)                                |
| `/admin/gc`     | Datastore.Audit (or Datastore.Backup)                                |

PBS filters the job lists by the privileges of the API token instead of failing the request: a token that lacks a privilege simply sees fewer (or no) jobs of that type. The builtin `Audit` role on `/` is enough for verify, prune and gc jobs and for local sync jobs. Sync jobs that use a remote are additionally filtered by `Remote.Audit`, which the `Audit` role does not include: grant the builtin `RemoteAudit` role on `/remote` (or the specific remote) so they are listed.

## Supported versions

We have tested the exporter with Proxmox Backup Server version **3.X** (see [Proxmox Backup Server Roadmap](https://pbs.proxmox.com/wiki/index.php/Roadmap)). If you have already tested the exporter with a newer version, or have encountered problems, please let us know.

## Release

Each release of the application includes Go-binary archives, checksums file, SBOMs and container images. 

The release workflow creates provenance for its builds using the [SLSA standard](https://slsa.dev), which conforms to the [Level 3 specification](https://slsa.dev/spec/v1.2/build-track-basics#build-l3). Each artifact can be verified using the `slsa-verifier` or `cosign` tool (see [Release verification](SECURITY.md#release-verification)).
