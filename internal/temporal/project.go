package temporal

import (
	"slices"
	"time"

	"chronos/internal/domain"
)

// Version holds a half-open interval over the observation axis. A nil upper
// bound means evidence supplies no later eligible interval for this knowledge.
type Version struct {
	From  time.Time
	Until *time.Time
	State domain.ResourceState
}

// Project materializes the complete visible observation history for each
// resource in records. The caller chooses a single durable knowledge cutoff.
func Project(records []domain.Record) []Version {
	index := indexSources(records, nil)
	byKey := make(map[string][]domain.Record)
	for _, record := range records {
		if stateObservation(record) {
			key := record.Resources[0].Key()
			byKey[key] = append(byKey[key], record)
		}
	}
	keys := make([]string, 0, len(byKey))
	for key := range byKey {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	versions := make([]Version, 0, len(records)+len(keys))
	for _, key := range keys {
		versions = append(versions, projectResource(byKey[key], index)...)
	}
	return versions
}

func projectResource(records []domain.Record, index identityIndex) []Version {
	slices.SortFunc(records, observationOrder)
	first := Instant(records[0].ObservedAt)
	previous := unknown(records[0].Resources[0])
	previous.Until = &first
	versions := []Version{{From: Minimum, Until: &first, State: previous}}
	var priorObservation, boundary, priorDeletionRun *time.Time
	hasPresent := false
	for offset := 0; offset < len(records); {
		from := Instant(records[offset].ObservedAt)
		end := offset + 1
		for end < len(records) && Instant(records[end].ObservedAt).Equal(from) {
			end++
		}
		state := mergeObservation(records[offset:end], index)
		state.PreviousAt = priorObservation
		if end < len(records) {
			until := Instant(records[end].ObservedAt)
			state.Until = &until
		}
		switch state.Status {
		case "present":
			if priorDeletionRun != nil {
				boundary = priorDeletionRun
			}
			hasPresent = true
			priorDeletionRun = nil
			state.Lifecycle = lifecycleKey(state.Key, boundary)
		case "deleted":
			if priorDeletionRun == nil {
				priorDeletionRun = &from
			}
			if hasPresent {
				state.Lifecycle = lifecycleKey(state.Key, boundary)
			}
		}
		// An ambiguous capture neither proves deletion nor clears an earlier
		// established deletion boundary.
		versions = append(versions, Version{From: from, Until: state.Until, State: state})
		priorObservation = &from
		offset = end
	}
	return versions
}
