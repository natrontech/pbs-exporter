package main

import (
	"encoding/json"
	"testing"
)

func TestAggregateSnapshotsKeepsTypesApart(t *testing.T) {
	body := `{"data":[
		{"backup-type":"ct","backup-id":"101","backup-time":300,"comment":"Komodo","size":10,"verification":{"state":"ok"}},
		{"backup-type":"ct","backup-id":"101","backup-time":200,"comment":"Komodo old","size":10,"verification":{"state":"failed"}},
		{"backup-type":"vm","backup-id":"101","backup-time":100,"comment":"PDM","size":10,"verification":{"state":"failed"}}
	]}`
	var response SnapshotResponse
	if err := json.Unmarshal([]byte(body), &response); err != nil {
		t.Fatal(err)
	}
	groups := aggregateSnapshots(response)
	if len(groups) != 2 {
		t.Fatalf("want 2 groups, got %d", len(groups))
	}
	ct := groups[backupGroup{"ct", "101"}]
	if ct.count != 2 || ct.lastTimeStamp != 300 || ct.lastVerify != "ok" || ct.name != "Komodo" {
		t.Errorf("ct/101 = %+v", *ct)
	}
	vm := groups[backupGroup{"vm", "101"}]
	if vm.count != 1 || vm.lastTimeStamp != 100 || vm.lastVerify != "failed" || vm.name != "PDM" {
		t.Errorf("vm/101 = %+v", *vm)
	}
}

// Shapes taken from issue #226: a finished snapshot carries the manifest
// fields (size, fingerprint, verification, comment); one still being written
// lists only the files present so far.
func TestAggregateSnapshotsSkipsUnfinished(t *testing.T) {
	body := `{"data":[
		{"backup-type":"vm","backup-id":"120","backup-time":1795141915,"comment":"web01","size":10737419174,"fingerprint":"x","verification":{"state":"ok"},
		 "files":[{"filename":"index.json.blob","size":501}]},
		{"backup-type":"vm","backup-id":"120","backup-time":1795178631,"files":[{"filename":"qemu-server.conf.blob"}]},
		{"backup-type":"vm","backup-id":"9070","backup-time":1795178631,"files":[{"filename":"qemu-server.conf.blob"}]},
		{"backup-type":"ct","backup-id":"200","backup-time":50,"comment":"empty","size":0}
	]}`
	var response SnapshotResponse
	if err := json.Unmarshal([]byte(body), &response); err != nil {
		t.Fatal(err)
	}
	groups := aggregateSnapshots(response)

	vm := groups[backupGroup{"vm", "120"}]
	if vm.count != 1 || vm.incompleteCount != 1 || vm.lastTimeStamp != 1795141915 || vm.lastVerify != "ok" || vm.name != "web01" {
		t.Errorf("running backup leaked into vm/120: %+v", *vm)
	}

	first := groups[backupGroup{"vm", "9070"}]
	if first.count != 0 || first.incompleteCount != 1 || first.lastTimeStamp != 0 {
		t.Errorf("first backup still running, vm/9070 = %+v", *first)
	}

	// A manifest with size 0 is finished; only a missing size means unfinished.
	ct := groups[backupGroup{"ct", "200"}]
	if ct.count != 1 || ct.incompleteCount != 0 || ct.lastTimeStamp != 50 {
		t.Errorf("ct/200 = %+v", *ct)
	}
}
