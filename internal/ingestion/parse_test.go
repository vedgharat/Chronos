package ingestion

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"chronos/internal/domain"
)

func readItems(t *testing.T, input, encoding string) ([]Item, error) {
	t.Helper()
	var items []Item
	err := Parse(t.Context(), strings.NewReader(input), encoding, func(i Item) error {
		items = append(items, i)
		return nil
	})
	return items, err
}

func TestCloudTrailLogAndLookupRetainSourceIdentity(t *testing.T) {
	event := `{"eventVersion":"1.11","eventID":"synthetic-trail","eventTime":"2026-01-15T10:52:00.123456789Z","recipientAccountId":"111122223333","awsRegion":"us-east-1","eventSource":"s3.amazonaws.com","eventName":"PutBucketPublicAccessBlock","userIdentity":{"arn":"arn:aws:iam::444455556666:role/synthetic-role","sessionContext":{"attributes":{"mfaAuthenticated":"true"}}},"requestParameters":{"bucketName":"chronos-synthetic-evidence"},"resources":[{"ARN":"arn:aws:s3:::chronos-synthetic-evidence","type":"AWS::S3::Bucket","accountId":"111122223333"}],"errorCode":"AccessDenied","sharedEventID":"synthetic-shared","requestID":"request-01"}`
	wrapper, err := json.Marshal(map[string]any{"Events": []any{map[string]string{"CloudTrailEvent": event, "EventId": "synthetic-trail"}}})
	if err != nil {
		t.Fatal(err)
	}
	logItems, err := readItems(t, `{"Records":[`+event+`]}`, "identity")
	if err != nil || len(logItems) != 1 {
		t.Fatalf("CloudTrail log: %+v, %v", logItems, err)
	}
	lookupItems, err := readItems(t, string(wrapper), "identity")
	if err != nil || len(lookupItems) != 1 {
		t.Fatalf("CloudTrail lookup: %+v, %v", lookupItems, err)
	}
	rec := logItems[0].Record
	if logItems[0].Disposition != "accepted" || rec.Kind != domain.Audit || rec.SourceID != "synthetic-trail" || rec.Outcome != "failed" {
		t.Fatalf("wrong event interpretation: %+v", logItems[0])
	}
	if rec.ObservedAt.Format("2006-01-02T15:04:05.999999999Z07:00") != "2026-01-15T10:52:00.123456Z" || rec.SharedEventID != "synthetic-shared" || rec.RequestID != "request-01" {
		t.Fatalf("wrong event metadata: %+v", rec)
	}
	if len(rec.Resources) != 1 || rec.Resources[0].Account != "111122223333" || rec.Resources[0].Type != "AWS::S3::Bucket" || rec.Resources[0].ID != "chronos-synthetic-evidence" {
		t.Fatalf("wrong resource scope: %+v", rec.Resources)
	}
	if rec.Actor != "arn:aws:iam::444455556666:role/synthetic-role" || !strings.Contains(string(rec.Attributes), "sessionContext") {
		t.Fatalf("actor or session missing: %+v", rec)
	}
	if lookupItems[0].Record.Fingerprint != rec.Fingerprint || rec.Fingerprint == "" || lookupItems[0].Locator != "/Events/0/CloudTrailEvent" || logItems[0].Locator != "/Records/0" {
		t.Fatalf("wrapper changed semantic identity: %+v vs %+v", lookupItems[0], logItems[0])
	}
}

func TestConfigSerializedGlobalAndUnsupported(t *testing.T) {
	const input = `{"configurationItems":[
		{"version":"1.3","accountId":"111122223333","awsRegion":"us-east-1","resourceType":"AWS::IAM::Role","resourceId":"AROAFAKEEXAMPLE","resourceName":"SyntheticRole","configurationItemCaptureTime":1768467600.123456789,"configurationStateId":"10","configurationItemStatus":"ResourceDiscovered","configuration":"{\"path\":\"/\",\"instanceProfileList\":[]}","recordingFrequency":"DAILY","relationships":[]},
		{"version":"1.3","accountId":"111122223333","awsRegion":"us-east-1","resourceType":"AWS::SomeService::Unknown","resourceId":"example-x","configurationItemCaptureTime":"2026-01-15T10:00:00Z","configurationStateId":"10","configurationItemStatus":"OK","configuration":{"present":true}},
		{"version":"7.0","accountId":"111122223333","awsRegion":"us-east-1","resourceType":"AWS::EC2::VPC","resourceId":"vpc-example","configurationItemCaptureTime":"2026-01-15T10:00:00Z","configurationStateId":"10","configurationItemStatus":"OK","configuration":null},
		{"accountId":"111122223333","awsRegion":"us-east-1","resourceType":"AWS::EC2::VPC","resourceId":"vpc-example","configurationItemCaptureTime":"invalid","configurationItemStatus":"OK"}]}`
	items, err := readItems(t, input, "identity")
	if err != nil || len(items) != 4 {
		t.Fatalf("items=%+v, error=%v", items, err)
	}
	rec := items[0].Record
	if items[0].Disposition != "accepted" || rec.Kind != domain.Configuration || rec.Region != "global" || rec.ObservedAt.Nanosecond() != 123456000 || rec.Frequency != "DAILY" || string(rec.Configuration) != `{"instanceProfileList":[],"path":"/"}` || rec.Relationships == nil {
		t.Fatalf("wrong configuration: %+v", items[0])
	}
	for _, i := range []int{1, 2} {
		if items[i].Disposition != "unsupported" || items[i].Record.Kind != domain.Unsupported || items[i].Record.SourceID == "" {
			t.Fatalf("item %d: %+v", i, items[i])
		}
	}
	if items[3].Disposition != "rejected" || items[3].Reason == "" || items[3].Locator != "/configurationItems/3" {
		t.Fatalf("invalid item was not reported: %+v", items[3])
	}
}

func TestParseRejectsMalformedArtifactsAndRetainsMalformedRows(t *testing.T) {
	for _, input := range []string{"", `{"Records":[]}`, `{"Records":[`, `{"Records":[null]} {}`, `{"Records":[null],"Records":[null]}`} {
		_, err := readItems(t, input, "identity")
		if err == nil {
			t.Errorf("expected artifact failure for %q", input)
		}
	}
	items, err := readItems(t, `{"Records":[null,{"eventID":"first","eventID":"second","eventTime":"2026-01-15T10:00:00Z","eventName":"Example"}]}`, "identity")
	if err != nil || len(items) != 2 || items[0].Disposition != "rejected" || items[1].Disposition != "rejected" {
		t.Fatalf("bad rows were not accounted for: %+v, %v", items, err)
	}
}

func TestGzipChecksumAndContext(t *testing.T) {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write([]byte(`{"Records":[null]}`)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	n := 0
	if err := Parse(t.Context(), bytes.NewReader(buf.Bytes()), "gzip", func(Item) error { n++; return nil }); err != nil || n != 1 {
		t.Fatalf("valid gzip parsed %d rows with %v", n, err)
	}
	b := buf.Bytes()
	b[len(b)-5] ^= 1
	if err := Parse(t.Context(), bytes.NewReader(b), "gzip", func(Item) error { return nil }); err == nil {
		t.Fatal("corrupted gzip was accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Parse(ctx, strings.NewReader("[]"), "identity", func(Item) error { return nil }); err != context.Canceled {
		t.Fatalf("cancelled parse returned %v", err)
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(`{"Records":[null]}`), false)
	f.Add([]byte{0x1f, 0x8b}, true)
	f.Add([]byte(`{"configurationItems":[{"configuration":"[]"}]}`), false)
	f.Fuzz(func(t *testing.T, data []byte, compressed bool) {
		encoding := "identity"
		if compressed {
			encoding = "gzip"
		}
		_ = Parse(t.Context(), bytes.NewReader(data), encoding, func(Item) error { return nil })
	})
}

func TestUnsupportedSyntaxAndDatabaseValues(t *testing.T) {
	input := `{"Records":[
		{"eventID":"nul","eventTime":"2026-01-15T10:00:00Z","eventName":"Synthetic","requestParameters":{"some":"\u0000"}},
		{"eventID":"magnitude","eventTime":"2026-01-15T10:00:00Z","eventName":"Synthetic","requestParameters":{"some":1e30000}},
		{"eventID":"future","eventVersion":"9.0","eventTime":"2026-01-15T10:00:00Z","eventName":"Synthetic","recipientAccountId":"111122223333","awsRegion":"us-east-1"}]}`
	items, err := readItems(t, input, "identity")
	if err != nil || len(items) != 3 || items[0].Disposition != "rejected" || items[1].Disposition != "rejected" || items[2].Disposition != "unsupported" {
		t.Fatalf("unexpected value interpretation: %+v, %v", items, err)
	}
	if rec := items[2].Record; rec.Kind != domain.Unsupported || rec.SourceID != "future" || rec.Account != "111122223333" {
		t.Fatalf("unsupported event identity was dropped: %+v", rec)
	}
}

func TestRecordReadBound(t *testing.T) {
	input := `{"Records":[{"data":"` + strings.Repeat("x", MaxRecordBytes+10) + `"}]}`
	items, err := readItems(t, input, "identity")
	if len(items) != 0 || !errors.Is(err, ErrInputLimit) {
		t.Fatalf("overlong record reached normalization: %+v, %v", items, err)
	}
}

func TestCloudTrailResourceOwnerIsNotEventRecipient(t *testing.T) {
	const input = `{"Records":[{"eventID":"shared-event","sharedEventID":"shared-activity","eventTime":"2026-01-15T10:00:00Z","eventName":"PutBucketPublicAccessBlock","eventSource":"s3.amazonaws.com","recipientAccountId":"111122223333","awsRegion":"us-east-1","resources":[{"ARN":"arn:aws:s3:::chronos-synthetic-evidence","type":"AWS::S3::Bucket","accountId":"444455556666"}],"requestParameters":{"bucketName":"chronos-synthetic-evidence"}}]}`
	items, err := readItems(t, input, "identity")
	if len(items) != 1 || err != nil {
		t.Fatalf("event did not parse: %+v, %v", items, err)
	}
	rec := items[0].Record
	if rec.Account != "111122223333" || len(rec.Resources) != 1 || rec.Resources[0].Account != "444455556666" {
		t.Fatalf("event recipient was confused with the resource owner: %+v", rec)
	}
}

func TestDemoFixturesHaveExpectedRecordKinds(t *testing.T) {
	fixtures := []struct {
		name  string
		count int
		last  domain.Kind
	}{
		{"01-base-config.json", 15, domain.Coverage},
		{"02-cloudtrail.json", 7, domain.Audit},
		{"03-late-config.json", 1, domain.Configuration},
		{"04-conflict-config.json", 2, domain.Configuration},
		{"05-recorder-stopped.json", 1, domain.Coverage},
		{"06-recorder-resumed.json", 1, domain.Coverage},
	}
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", "fixtures", fixture.name))
			if err != nil {
				t.Fatal(err)
			}
			items, err := readItems(t, string(data), "identity")
			if err != nil || len(items) != fixture.count {
				t.Fatalf("expected %d rows, got %d with %v", fixture.count, len(items), err)
			}
			for _, item := range items {
				if item.Disposition != Accepted {
					t.Fatalf("unexpected disposition at %s: %s", item.Locator, item.Reason)
				}
			}
			if last := items[len(items)-1].Record; last.Kind != fixture.last {
				t.Fatalf("expected last item to be %s, got %s", fixture.last, last.Kind)
			}
		})
	}
}

func BenchmarkConfigFixture(b *testing.B) {
	data, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "01-base-config.json"))
	if err != nil {
		b.Fatal(err)
	}
	reader := bytes.NewReader(data)
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		reader.Reset(data)
		if err := Parse(b.Context(), reader, "identity", func(Item) error { return nil }); err != nil {
			b.Fatal(err)
		}
	}
}
