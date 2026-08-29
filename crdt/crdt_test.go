package crdt

import (
	"testing"
	"time"
)

func TestVectorClockIncrement(t *testing.T) {
	vc := NewVectorClock()
	vc.Increment("us-east")
	vc.Increment("us-east")
	vc.Increment("eu-west")

	if vc["us-east"] != 2 {
		t.Errorf("us-east clock: got %d, want 2", vc["us-east"])
	}
	if vc["eu-west"] != 1 {
		t.Errorf("eu-west clock: got %d, want 1", vc["eu-west"])
	}
}

func TestVectorClockMerge(t *testing.T) {
	vc1 := NewVectorClock()
	vc1["us-east"] = 3
	vc1["eu-west"] = 1

	vc2 := NewVectorClock()
	vc2["us-east"] = 2
	vc2["eu-west"] = 4

	vc1.Merge(vc2)

	if vc1["us-east"] != 3 {
		t.Errorf("us-east after merge: got %d, want 3", vc1["us-east"])
	}
	if vc1["eu-west"] != 4 {
		t.Errorf("eu-west after merge: got %d, want 4", vc1["eu-west"])
	}
}

func TestVectorClockCompare(t *testing.T) {
	vc1 := NewVectorClock()
	vc1["a"] = 3
	vc1["b"] = 2

	vc2 := NewVectorClock()
	vc2["a"] = 2
	vc2["b"] = 3

	// Concurrent (incomparable)
	if vc1.Compare(vc2) != 0 {
		t.Errorf("Expected concurrent (0), got %d", vc1.Compare(vc2))
	}

	// vc3 dominates vc1
	vc3 := NewVectorClock()
	vc3["a"] = 4
	vc3["b"] = 3
	if vc3.Compare(vc1) != 1 {
		t.Errorf("Expected vc3 > vc1 (1), got %d", vc3.Compare(vc1))
	}

	// vc1 dominated by vc3
	if vc1.Compare(vc3) != -1 {
		t.Errorf("Expected vc1 < vc3 (-1), got %d", vc1.Compare(vc3))
	}
}

func TestVectorClockCopy(t *testing.T) {
	vc := NewVectorClock()
	vc["a"] = 5

	cp := vc.Copy()
	cp["a"] = 10

	if vc["a"] != 5 {
		t.Errorf("Original mutated: got %d, want 5", vc["a"])
	}
}

func TestLWWRegisterSet(t *testing.T) {
	reg := &LWWRegister{Value: "old", Timestamp: time.Now(), Clock: NewVectorClock(), Region: "a"}
	reg.Clock["a"] = 1

	// Concurrent update with newer timestamp
	updated := reg.Set("new", time.Now().Add(time.Second), NewVectorClock(), "b")
	if !updated {
		t.Error("Expected update to succeed")
	}
	if reg.Value != "new" {
		t.Errorf("Value: got %q, want %q", reg.Value, "new")
	}
}

func TestLWWRegisterCausalOrder(t *testing.T) {
	reg := &LWWRegister{Value: "v1", Clock: NewVectorClock(), Region: "a"}
	reg.Clock["a"] = 5

	// Incoming with lower clock (should be rejected)
	otherClock := NewVectorClock()
	otherClock["a"] = 3
	updated := reg.Set("v2", time.Time{}, otherClock, "a")
	if updated {
		t.Error("Expected causal reject to fail")
	}
	if reg.Value != "v1" {
		t.Errorf("Value should remain v1, got %q", reg.Value)
	}
}

func TestLWWRegisterMerge(t *testing.T) {
	reg1 := &LWWRegister{Value: "a", Clock: NewVectorClock(), Region: "x", Timestamp: time.Now()}
	reg1.Clock["x"] = 1

	reg2 := &LWWRegister{Value: "b", Clock: NewVectorClock(), Region: "y", Timestamp: time.Now().Add(time.Second)}
	reg2.Clock["y"] = 1

	reg1.Merge(reg2)

	if reg1.Value != "b" {
		t.Errorf("After merge, value should be b, got %q", reg1.Value)
	}
}

func TestReplicatorRegisterRegion(t *testing.T) {
	r := NewReplicator("local")
	r.RegisterRegion("us-east", "http://us-east:8080")
	r.RegisterRegion("eu-west", "http://eu-west:8080")

	regions := r.GetRegions()
	if len(regions) != 2 {
		t.Errorf("Region count: got %d, want 2", len(regions))
	}
	if regions["us-east"].Address != "http://us-east:8080" {
		t.Errorf("us-east address: got %q", regions["us-east"].Address)
	}
}

func TestReplicatorLocalUpdate(t *testing.T) {
	r := NewReplicator("local")
	evt := r.LocalUpdate("global:db_host", "localhost", "update")

	if evt.Path != "global:db_host" {
		t.Errorf("Event path: got %q, want %q", evt.Path, "global:db_host")
	}
	if evt.Register.Value != "localhost" {
		t.Errorf("Event value: got %q, want %q", evt.Register.Value, "localhost")
	}
	if evt.Register.Region != "local" {
		t.Errorf("Event region: got %q, want %q", evt.Register.Region, "local")
	}
}

func TestReplicatorApplyRemote(t *testing.T) {
	r := NewReplicator("local")

	evt := &ReplicationEvent{
		Path: "global:setting",
		Register: LWWRegister{
			Value:    "remote-value",
			Clock:   VectorClock{"us-east": 5},
			Region:   "us-east",
		},
		Type:      "update",
		CreatedAt: time.Now().UTC(),
	}

	applied := r.ApplyRemoteUpdate(evt)
	if !applied {
		t.Error("Expected remote update to be applied")
	}

	events := r.GetEvents()
	if len(events) != 1 {
		t.Errorf("Event count: got %d, want 1", len(events))
	}
}

func TestReplicatorClock(t *testing.T) {
	r := NewReplicator("local")
	r.LocalUpdate("a", "1", "update")
	r.LocalUpdate("b", "2", "update")

	clock := r.GetClock()
	if clock["local"] < 2 {
		t.Errorf("Local clock: got %d, want >= 2", clock["local"])
	}
}

func TestReplicatorHealth(t *testing.T) {
	r := NewReplicator("local")
	r.RegisterRegion("a", "http://a:8080")
	r.RegisterRegion("b", "http://b:8080")

	if !r.IsHealthy() {
		t.Error("Expected healthy when all regions healthy")
	}

	r.regions["a"].Healthy = false
	if r.IsHealthy() {
		t.Error("Expected unhealthy when a region is unhealthy")
	}
}

func TestConflictResolverNoConflicts(t *testing.T) {
	cr := &ConflictResolver{}
	regions := map[string]map[string]string{
		"us-east": {"a": "same", "b": "val"},
		"eu-west": {"a": "same", "c": "other"},
	}
	conflicts := cr.DetectConflicts(regions)
	if len(conflicts) != 0 {
		t.Errorf("Conflicts: got %d, want 0", len(conflicts))
	}
}

func TestConflictResolverWithConflicts(t *testing.T) {
	cr := &ConflictResolver{}
	regions := map[string]map[string]string{
		"us-east": {"a": "value1"},
		"eu-west": {"a": "value2"},
	}
	conflicts := cr.DetectConflicts(regions)
	if len(conflicts) != 1 {
		t.Errorf("Conflicts: got %d, want 1", len(conflicts))
	}
	if conflicts[0] != "a" {
		t.Errorf("Conflict path: got %q, want %q", conflicts[0], "a")
	}
}

func TestReplicatorChannel(t *testing.T) {
	r := NewReplicator("local")
	ch := r.GetChannel()
	if ch == nil {
		t.Error("Expected non-nil channel")
	}
}

func TestConcurrentReplicatorAccess(t *testing.T) {
	r := NewReplicator("local")
	done := make(chan bool)

	go func() {
		for i := 0; i < 100; i++ {
			r.LocalUpdate("path", "val", "update")
		}
		done <- true
	}()

	go func() {
		for i := 0; i < 100; i++ {
			r.GetEvents()
		}
		done <- true
	}()

	<-done
	<-done

	events := r.GetEvents()
	if len(events) != 100 {
		t.Errorf("Events: got %d, want 100", len(events))
	}
}
