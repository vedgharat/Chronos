package temporal

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"chronos/internal/domain"
)

func FuzzIntervalBoundaries(f *testing.F) {
	f.Add([]byte{1, 3, 5, 0, 0, 1, 2, 1, 3, 55, 4, 3, 5})
	f.Add([]byte{15, 2, 0, 9, 0, 4, 0, 9, 0, 5})
	f.Add([]byte{0, 0})
	f.Fuzz(func(t *testing.T, input []byte) {
		if len(input) < 2 || len(input) > 128 {
			return
		}
		at := epoch.Add(time.Duration(input[0]%64)*time.Microsecond + time.Duration(int(input[1]%3)-1)*time.Nanosecond)
		revision := int64(input[1] % 8)
		records := make([]domain.Record, 0, (len(input)-2)/4)
		eligible := make([]domain.Record, 0, cap(records))
		for ix := 2; ix+4 <= len(input); ix += 4 {
			a, b, c, d := input[ix], input[ix+1], input[ix+2], input[ix+3]
			key := bucket
			key.ID = fmt.Sprintf("synthetic-%d", a%4)
			id := fmt.Sprintf("%s/%d", key.ID, d%13)
			kind := []domain.Kind{domain.Configuration, domain.Deletion, domain.Audit, domain.Coverage, domain.Unsupported}[int(b)%5]
			value := fmt.Sprintf(`{"v":%d}`, c%5)
			record := observation(key, 0, int64(c%10), id, value, kind)
			record.ObservedAt = epoch.Add(time.Duration(a%64)*time.Microsecond + time.Duration(b)*time.Nanosecond)
			if kind == domain.Coverage {
				record.Status = "resource_not_recorded"
			}
			record.Fingerprint = fmt.Sprintf("%d/%d/%s", a, b, value)
			records = append(records, record)
			if record.Revision <= revision {
				eligible = append(eligible, record)
			}
		}
		left, right := Replay(records, at, revision), read(Project(eligible), Instant(at))
		if !reflect.DeepEqual(left, right) {
			t.Fatalf("different result at %s revision %d", at, revision)
		}
	})
}
