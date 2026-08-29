// Package crdt provides multi-region replication with conflict-free replicated data types.
package crdt

import (
	"fmt"
	"sort"
	"sync"
	"time"
)

// VectorClock is a logical clock for tracking causality across regions.
type VectorClock map[string]int64

// NewVectorClock creates a new vector clock.
func NewVectorClock() VectorClock {
	return make(VectorClock)
}

// Increment increments the clock for a region.
func (vc VectorClock) Increment(region string) {
	vc[region]++
}

// Merge merges another vector clock into this one (taking max).
func (vc VectorClock) Merge(other VectorClock) {
	for r, c := range other {
		if c > vc[r] {
			vc[r] = c
		}
	}
}

// Compare compares two vector clocks.
// Returns -1 if vc < other, 1 if vc > other, 0 if concurrent/incomparable.
func (vc VectorClock) Compare(other VectorClock) int {
	dominates := false
	dominated := false

	allRegions := make(map[string]bool)
	for r := range vc {
		allRegions[r] = true
	}
	for r := range other {
		allRegions[r] = true
	}

	for r := range allRegions {
		if vc[r] > other[r] {
			dominates = true
		} else if vc[r] < other[r] {
			dominated = true
		}
	}

	if dominates && !dominated {
		return 1
	}
	if dominated && !dominates {
		return -1
	}
	return 0
}

// Copy returns a deep copy of the vector clock.
func (vc VectorClock) Copy() VectorClock {
	c := make(VectorClock, len(vc))
	for r, v := range vc {
		c[r] = v
	}
	return c
}

// LWWRegister is a last-write-wins register using vector clocks + timestamps.
type LWWRegister struct {
	Value     string      `json:"value"`
	Timestamp time.Time   `json:"timestamp"`
	Clock     VectorClock `json:"clock"`
	Region    string      `json:"region"`
	TieBreak  int         `json:"tie_break"`
}

// Set updates the register if incoming causally dominates or has higher tie-break.
func (r *LWWRegister) Set(value string, timestamp time.Time, clock VectorClock, region string) bool {
	// If incoming clock has no entries, treat as concurrent (accept based on timestamp)
	if len(clock) == 0 {
		if timestamp.After(r.Timestamp) || (timestamp.Equal(r.Timestamp) && region > r.Region) {
			r.Value = value
			r.Timestamp = timestamp
			r.Clock.Merge(clock)
			r.Region = region
			r.TieBreak++
			return true
		}
		return false
	}
	
	cmp := r.Clock.Compare(clock)
	
	if cmp == -1 {
		// incoming causally dominates
		r.Value = value
		r.Timestamp = timestamp
		r.Clock = clock.Copy()
		r.Region = region
		r.TieBreak++
		return true
	}
	if cmp == 1 {
		// existing dominates, reject
		return false
	}
	// concurrent: use timestamp, then tie-break
	if timestamp.After(r.Timestamp) || (timestamp.Equal(r.Timestamp) && region > r.Region) {
		r.Value = value
		r.Timestamp = timestamp
		r.Clock.Merge(clock)
		r.Region = region
		r.TieBreak++
		return true
	}
	return false
}

// Merge merges another register into this one (CRDT merge).
func (r *LWWRegister) Merge(other *LWWRegister) bool {
	return r.Set(other.Value, other.Timestamp, other.Clock, other.Region)
}

// ReplicationEvent represents a config replication event.
type ReplicationEvent struct {
	ID        string      `json:"id"`
	Path      string      `json:"path"`
	Register  LWWRegister `json:"register"`
	Type      string      `json:"type"` // update, delete
	CreatedAt time.Time   `json:"created_at"`
}

// RemoteRegion represents a remote replica.
type RemoteRegion struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	Healthy bool   `json:"healthy"`
}

// Replicator handles multi-region config replication.
type Replicator struct {
	mu       sync.RWMutex
	region   string
	clock    VectorClock
	regions  map[string]*RemoteRegion
	events   []ReplicationEvent
	ch       chan ReplicationEvent
}

// NewReplicator creates a new replicator for a region.
func NewReplicator(region string) *Replicator {
	r := &Replicator{
		region:  region,
		clock:   NewVectorClock(),
		regions: make(map[string]*RemoteRegion),
		events:  make([]ReplicationEvent, 0),
		ch:      make(chan ReplicationEvent, 100),
	}
	go r.eventLoop()
	return r
}

// RegisterRegion registers a remote region for replication.
func (r *Replicator) RegisterRegion(name, address string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.regions[name] = &RemoteRegion{
		Name:    name,
		Address: address,
		Healthy: true,
	}
}

// LocalUpdate records a local config change and broadcasts it.
func (r *Replicator) LocalUpdate(path, value, opType string) *ReplicationEvent {
	r.mu.Lock()
	r.clock.Increment(r.region)
	evt := ReplicationEvent{
		ID:   r.region + "-" + fmt.Sprintf("%d", len(r.events)),
		Path: path,
		Register: LWWRegister{
			Value:     value,
			Timestamp: time.Now().UTC(),
			Clock:     r.clock.Copy(),
			Region:    r.region,
			TieBreak:  len(r.events),
		},
		Type:      opType,
		CreatedAt: time.Now().UTC(),
	}
	r.events = append(r.events, evt)
	r.mu.Unlock()

	select {
	case r.ch <- evt:
	default:
	}

	return &evt
}

// ApplyRemoteUpdate applies a remote replication event.
func (r *Replicator) ApplyRemoteUpdate(evt *ReplicationEvent) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.clock.Merge(evt.Register.Clock)
	r.events = append(r.events, *evt)
	return true
}

// GetEvents returns all replication events sorted by time.
func (r *Replicator) GetEvents() []ReplicationEvent {
	r.mu.RLock()
	defer r.mu.RUnlock()
	result := make([]ReplicationEvent, len(r.events))
	copy(result, r.events)
	sort.Slice(result, func(i, j int) bool {
		return result[i].CreatedAt.Before(result[j].CreatedAt)
	})
	return result
}

// GetRegions returns registered regions.
func (r *Replicator) GetRegions() map[string]*RemoteRegion {
	r.mu.RLock()
	defer r.mu.RUnlock()
	result := make(map[string]*RemoteRegion)
	for k, v := range r.regions {
		result[k] = v
	}
	return result
}

// GetClock returns the current vector clock.
func (r *Replicator) GetClock() VectorClock {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.clock.Copy()
}

// IsHealthy checks if all regions are healthy.
func (r *Replicator) IsHealthy() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, reg := range r.regions {
		if !reg.Healthy {
			return false
		}
	}
	return true
}

// GetChannel returns the event channel for subscribers.
func (r *Replicator) GetChannel() <-chan ReplicationEvent {
	return r.ch
}

func (r *Replicator) eventLoop() {
	for evt := range r.ch {
		_ = evt
		// Production: push to remote regions via gRPC/HTTP
	}
}

// ConflictResolver detects conflicts between replicas.
type ConflictResolver struct{}

// DetectConflicts returns paths with conflicting values across regions.
func (cr *ConflictResolver) DetectConflicts(regions map[string]map[string]string) []string {
	allPaths := make(map[string]map[string]string)
	for region, configs := range regions {
		for path, value := range configs {
			if allPaths[path] == nil {
				allPaths[path] = make(map[string]string)
			}
			allPaths[path][region] = value
		}
	}
	
	conflicts := make([]string, 0)
	for path, regionValues := range allPaths {
		values := make(map[string]bool)
		for _, v := range regionValues {
			values[v] = true
		}
		if len(values) > 1 {
			conflicts = append(conflicts, path)
		}
	}
	
	sort.Strings(conflicts)
	return conflicts
}
