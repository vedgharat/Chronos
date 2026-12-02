package analysis

import (
	"encoding/json"
	"testing"
	"time"

	"chronos/internal/domain"
)

var (
	stamp     = time.Date(2026, 1, 15, 11, 0, 0, 0, time.UTC)
	bucketKey = domain.ResourceKey{Provider: "aws", Account: "111122223333", Region: "us-east-1", Type: "AWS::S3::Bucket", ID: "chronos-synthetic-evidence"}
)

func TestRuleEngineUsesRecordedFieldsAndUnknowns(t *testing.T) {
	state := domain.ResourceState{
		Key: bucketKey, Status: "present", Provenance: "observed", ObservedAt: stamp,
		Supplementary: json.RawMessage(`{
			"PublicAccessBlockConfiguration": "{\"blockPublicAcls\":true,\"ignorePublicAcls\":true,\"blockPublicPolicy\":false,\"restrictPublicBuckets\":true}",
			"ServerSideEncryptionConfiguration": {"rules":[{"applyServerSideEncryptionByDefault":{"sseAlgorithm":"AES256"}}]}
		}`),
		Evidence: []domain.Ref{{ArtifactID: "capture", Locator: "/configurationItems/0"}},
	}
	for _, tc := range []struct{ rule, result string }{{"s3-public-access-block", "fail"}, {"s3-default-encryption", "pass"}} {
		f := findingFor(Findings(domain.Snapshot{At: stamp, Revision: 1, Resources: []domain.ResourceState{state}}), tc.rule)
		if f.Outcome != tc.result || f.Version == 0 || len(f.Evidence) == 0 {
			t.Fatalf("unexpected evaluation: %+v", f)
		}
	}
	state.Supplementary = json.RawMessage(`{"PublicAccessBlockConfiguration":{"blockPublicAcls":false}}`)
	got := findingFor(Findings(domain.Snapshot{Resources: []domain.ResourceState{state}}), "s3-public-access-block")
	if got.Outcome != "unknown" {
		t.Fatalf("partial capture converted into a definite result: %+v", got)
	}
	state.Status, state.Provenance = "unknown", "conflicting"
	got = findingFor(Findings(domain.Snapshot{Resources: []domain.ResourceState{state}}), "s3-default-encryption")
	if got.Outcome != "unknown" {
		t.Fatalf("conflict converted into a definite result: %+v", got)
	}
}

func TestSerializedSupplementaryMustBeUnambiguous(t *testing.T) {
	for _, value := range []string{
		`{"blockPublicAcls":true,"blockPublicAcls":false,"ignorePublicAcls":true,"blockPublicPolicy":true,"restrictPublicBuckets":true}`,
		`{"blockPublicAcls":true,"ignorePublicAcls":true,"blockPublicPolicy":true,"restrictPublicBuckets":true} trailing`,
	} {
		raw, err := json.Marshal(map[string]string{"PublicAccessBlockConfiguration": value})
		if err != nil {
			t.Fatal(err)
		}
		state := domain.ResourceState{Key: bucketKey, Status: "present", Provenance: "observed", Supplementary: raw}
		got := findingFor(runRules(state), "s3-public-access-block")
		if got.Outcome != "unknown" {
			t.Fatalf("invalid serialized supplementary JSON established a finding: %+v", got)
		}
	}
}

func findingFor(findings []Finding, rule string) Finding {
	for _, f := range findings {
		if f.RuleID == rule {
			return f
		}
	}
	return Finding{}
}

func TestSemanticDiffPreservesMissingAndJSONTypes(t *testing.T) {
	before := domain.ResourceState{
		Key: bucketKey, Status: "present", Provenance: "observed",
		Configuration: json.RawMessage(`{"nullToMissing":null,"falseToZero":false,"unchanged":1.00,"order":[0,1],"a/b":{}}`),
	}
	after := before
	after.Configuration = json.RawMessage(`{"falseToZero":0,"unchanged":1e0,"order":[1,0],"a/b":[]}`)
	result := Compare(domain.Snapshot{At: stamp, Revision: 1, Resources: []domain.ResourceState{before}},
		domain.Snapshot{At: stamp, Revision: 2, Resources: []domain.ResourceState{after}})
	if !result.KnowledgeChanged || len(result.Changes) != 1 {
		t.Fatalf("unexpected result: %+v", result)
	}
	change := result.Changes[0]
	if change.Basis != "knowledge" || len(change.Configuration) != 5 {
		t.Fatalf("unexpected diff: %+v", change)
	}
	for _, field := range change.Configuration {
		switch field.Path {
		case "/nullToMissing":
			if !field.Before.Present || field.Before.Value != nil || field.After.Present {
				t.Fatalf("missing and null conflated: %+v", field)
			}
		case "/falseToZero":
			if field.Before.Value != false || field.After.Value != json.Number("0") {
				t.Fatalf("false and zero conflated: %+v", field)
			}
		case "/a~1b", "/order/0", "/order/1":
		default:
			t.Fatalf("unexpected field diff: %+v", field)
		}
	}
}

func TestFirstObservationDoesNotClaimCreationAndUnknownDoesNotClaimRemoval(t *testing.T) {
	unknown := domain.ResourceState{Key: bucketKey, Status: "unknown", Provenance: "unknown"}
	known := domain.ResourceState{Key: bucketKey, Status: "present", Provenance: "observed", Configuration: json.RawMessage(`{}`)}
	deleted := domain.ResourceState{Key: bucketKey, Status: "deleted", Provenance: "observed"}
	for _, tc := range []struct {
		a, b domain.ResourceState
		kind string
	}{
		{unknown, known, "unknown_to_known"}, {known, unknown, "known_to_unknown"}, {known, deleted, "removed"}, {deleted, known, "added"},
	} {
		diff := Compare(domain.Snapshot{Resources: []domain.ResourceState{tc.a}}, domain.Snapshot{Resources: []domain.ResourceState{tc.b}})
		if len(diff.Changes) != 1 || diff.Changes[0].Kind != tc.kind {
			t.Fatalf("unexpected %q -> %q comparison: %+v", tc.a.Status, tc.b.Status, diff)
		}
	}
}

func TestCorrelationRequiresMoreThanTimeAndPreservesCandidates(t *testing.T) {
	prior := stamp.Add(-time.Hour)
	state := domain.ResourceState{
		Key: bucketKey, Status: "present", Provenance: "observed", ObservedAt: stamp, PreviousAt: &prior,
		RelatedEvents: []string{"linked"}, Evidence: []domain.Ref{{ArtifactID: "config", Locator: "0"}},
	}
	record := func(id, outcome, op string, keys ...domain.ResourceKey) domain.Record {
		return domain.Record{ID: id, SourceID: id, Provider: "aws", Account: bucketKey.Account, Region: bucketKey.Region, Kind: domain.Audit,
			Outcome: outcome, Operation: op, Resources: keys, ObservedAt: stamp.Add(-time.Minute), Evidence: domain.Ref{ArtifactID: "log", Locator: id}}
	}
	otherAccount := bucketKey
	otherAccount.Account = "999900006666"
	results := Correlate(state, []domain.Record{
		record("linked", "succeeded", "PutPublicAccessBlock"),
		record("successful", "succeeded", "PutPublicAccessBlock", bucketKey),
		record("failed", "failed", "PutPublicAccessBlock", bucketKey),
		record("nearby-only", "succeeded", "PutPublicAccessBlock"),
		record("different-scoped-bucket", "succeeded", "PutPublicAccessBlock", otherAccount),
		record("operation-unknown", "unknown", "SomeUnrecognizedEvent", bucketKey),
	})
	want := map[string]string{"linked": "direct", "successful": "strong", "failed": "insufficient", "operation-unknown": "possible"}
	if len(results) != len(want) {
		t.Fatalf("unexpected candidates: %+v", results)
	}
	for _, got := range results {
		if got.Category != want[got.Event.ID] || len(got.Reasons) < 2 || len(got.Evidence) != 2 {
			t.Fatalf("not evidence-backed: %+v", got)
		}
	}
}

func TestRecordedSecurityIndicatorsAreBounded(t *testing.T) {
	cases := []struct{ typ, rule, config, want string }{
		{"AWS::EC2::SecurityGroup", "sg-sensitive-world-ingress", `{"ipPermissions":[{"ipProtocol":"tcp","fromPort":22,"toPort":22,"ipRanges":["0.0.0.0/0"]}]}`, "fail"},
		{"AWS::EC2::SecurityGroup", "sg-sensitive-world-ingress", `{"ipPermissions":[{"ipProtocol":"-1","ipv6Ranges":[{"cidrIpv6":"::/0"}]}]}`, "fail"},
		{"AWS::EC2::SecurityGroup", "sg-sensitive-world-ingress", `{"ipPermissions":[{"ipProtocol":"tcp"}]}`, "unknown"},
		{"AWS::EC2::SecurityGroup", "sg-sensitive-world-ingress", `{"ipPermissions":[]}`, "pass"},
		{"AWS::EC2::Instance", "ec2-imdsv2", `{"metadataOptions":{"httpTokens":"required"}}`, "pass"},
		{"AWS::RDS::DBInstance", "rds-public-access", `{"publiclyAccessible":null}`, "unknown"},
		{"AWS::RDS::DBInstance", "rds-encryption", `{"storageEncrypted":false}`, "fail"},
		{"AWS::CloudTrail::Trail", "cloudtrail-logging", `{"isLogging":true}`, "pass"},
		{"AWS::CloudTrail::Trail", "cloudtrail-log-validation", `{"logFileValidationEnabled":true}`, "pass"},
		{"AWS::IAM::Policy", "iam-broad-action", `{"policyDocument":{"Statement":[{"Effect":"Allow","Action":"s3:*","Resource":"*"}]}}`, "fail"},
		{"AWS::IAM::Policy", "iam-broad-action", `{"policyDocument":{"Statement":{"Effect":"Allow","NotAction":"s3:*","Resource":"*"}}}`, "unknown"},
		{"AWS::IAM::Policy", "iam-broad-action", `{"policyDocument":{"Statement":{"Effect":"Allow","Action":["s3:Get*"],"Resource":"*"}}}`, "pass"},
	}
	for _, tc := range cases {
		t.Run(tc.rule+"/"+tc.want, func(t *testing.T) {
			r := domain.ResourceState{Key: domain.ResourceKey{Type: tc.typ, ID: "synthetic"}, Status: "present", Provenance: "observed", Configuration: json.RawMessage(tc.config)}
			got := findingFor(Findings(domain.Snapshot{Resources: []domain.ResourceState{r}}), tc.rule)
			if got.Outcome != tc.want {
				t.Fatalf("want %s, got %+v", tc.want, got)
			}
		})
	}
}
