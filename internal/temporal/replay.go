package temporal

import (
	"slices"
	"time"

	"chronos/internal/domain"
)

// Replay is the correctness oracle for projection. It examines immutable
// observations at a single cutoff, never reading a projected interval.
func Replay(records []domain.Record, at time.Time, revision int64) []domain.ResourceState {
	at = Instant(at)
	index := indexSources(records, &revision)
	byResource := make(map[string]*replayResource)
	for _, record := range records {
		if record.Revision > revision || !IdentifiesResource(record) {
			continue
		}
		key := record.Resources[0]
		resource, exists := byResource[key.Key()]
		if !exists {
			resource = &replayResource{key: key, captures: make(map[time.Time][]domain.Record)}
			byResource[key.Key()] = resource
		}
		if !stateObservation(record) {
			continue
		}
		sourceAt := Instant(record.ObservedAt)
		if sourceAt.After(at) {
			if resource.next == nil || sourceAt.Before(*resource.next) {
				resource.next = &sourceAt
			}
		} else {
			resource.captures[sourceAt] = append(resource.captures[sourceAt], record)
		}
	}
	ids := make([]string, 0, len(byResource))
	for id := range byResource {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	out := make([]domain.ResourceState, 0, len(ids))
	for _, id := range ids {
		out = append(out, byResource[id].state(index, at))
	}
	return out
}

type replayResource struct {
	key      domain.ResourceKey
	captures map[time.Time][]domain.Record
	next     *time.Time
}

func (resource *replayResource) state(index identityIndex, at time.Time) domain.ResourceState {
	if len(resource.captures) == 0 {
		state := unknown(resource.key)
		state.Until = resource.next
		return state
	}
	points := make([]time.Time, 0, len(resource.captures))
	for instant := range resource.captures {
		points = append(points, instant)
	}
	slices.SortFunc(points, time.Time.Compare)
	latest := len(points) - 1
	state := mergeObservation(resource.captures[points[latest]], index)
	state.Until = resource.next
	if latest > 0 {
		state.PreviousAt = &points[latest-1]
	}
	if state.Status == "unknown" {
		return state
	}
	// Search backwards for the visible present lifecycle, then locate the
	// first deletion in the run immediately preceding that lifecycle.
	present := latest
	if state.Status == "deleted" {
		for present >= 0 && !resource.isPresent(index, points[present]) {
			present--
		}
	}
	if present < 0 {
		return At(state, at)
	}
	var anchor *time.Time
	for i := present - 1; i >= 0; i-- {
		switch mergeObservation(resource.captures[points[i]], index).Status {
		case "deleted":
			anchor = &points[i]
		case "present":
			if anchor != nil {
				state.Lifecycle = lifecycleKey(state.Key, anchor)
				return At(state, at)
			}
		}
	}
	state.Lifecycle = lifecycleKey(state.Key, anchor)
	return At(state, at)
}

func (resource *replayResource) isPresent(index identityIndex, point time.Time) bool {
	return mergeObservation(resource.captures[point], index).Status == "present"
}
