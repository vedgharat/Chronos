package aws

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"chronos/internal/domain"
	"chronos/internal/ingestion"

	sdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"
	trailtypes "github.com/aws/aws-sdk-go-v2/service/cloudtrail/types"
	"github.com/aws/aws-sdk-go-v2/service/configservice"
	configtypes "github.com/aws/aws-sdk-go-v2/service/configservice/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

type lookupMock func(context.Context, *cloudtrail.LookupEventsInput) (*cloudtrail.LookupEventsOutput, error)

func (m lookupMock) LookupEvents(ctx context.Context, in *cloudtrail.LookupEventsInput, _ ...func(*cloudtrail.Options)) (*cloudtrail.LookupEventsOutput, error) {
	return m(ctx, in)
}

type historyMock func(context.Context, *configservice.GetResourceConfigHistoryInput) (*configservice.GetResourceConfigHistoryOutput, error)

func (m historyMock) GetResourceConfigHistory(ctx context.Context, in *configservice.GetResourceConfigHistoryInput, _ ...func(*configservice.Options)) (*configservice.GetResourceConfigHistoryOutput, error) {
	return m(ctx, in)
}

type identityMock struct{ account string }

func (m identityMock) GetCallerIdentity(_ context.Context, _ *sts.GetCallerIdentityInput, _ ...func(*sts.Options)) (*sts.GetCallerIdentityOutput, error) {
	return &sts.GetCallerIdentityOutput{Account: &m.account}, nil
}

var exampleWindow = Window{
	From: time.Date(2026, 1, 15, 9, 0, 0, 0, time.UTC),
	To:   time.Date(2026, 1, 15, 13, 0, 0, 0, time.UTC),
}

func TestOpenRequiresExplicitEnableAndAccountScope(t *testing.T) {
	if _, err := Open(t.Context(), Scope{}); !errors.Is(err, ErrDisabled) {
		t.Fatalf("default open returned %v", err)
	}
	// Validate the target role before loading the SDK credential provider.
	if _, err := Open(t.Context(), Scope{
		Enabled: true, Account: "111122223333", Region: "us-east-1",
		RoleARN: "arn:aws:iam::444455556666:role/demo/Synthetic",
	}); err == nil {
		t.Fatal("accepted a role outside the selected account")
	}
	if err := verifyIdentity(t.Context(), identityMock{account: "444455556666"}, "111122223333"); err == nil {
		t.Fatal("accepted a caller outside the selected account")
	}
}

func TestLookupPaginationProducesIndependentIngestibleArtifacts(t *testing.T) {
	const event = `{"eventVersion":"1.11","eventID":"fixture-audit","eventTime":"2026-01-15T10:00:00Z","eventSource":"s3.amazonaws.com","eventName":"GetBucketEncryption","recipientAccountId":"111122223333","awsRegion":"us-east-1"}`
	calls := 0
	a := Adapter{
		maxPages: 2,
		trail: lookupMock(func(_ context.Context, in *cloudtrail.LookupEventsInput) (*cloudtrail.LookupEventsOutput, error) {
			calls++
			if !in.StartTime.Equal(exampleWindow.From) || !in.EndTime.Equal(exampleWindow.To) || sdk.ToInt32(in.MaxResults) != 25 {
				t.Fatalf("lookup was unbounded: %+v", in)
			}
			out := &cloudtrail.LookupEventsOutput{Events: []trailtypes.Event{{CloudTrailEvent: sdk.String(event), EventId: sdk.String("fixture-audit")}}}
			switch calls {
			case 1:
				if in.NextToken != nil {
					t.Fatal("first request unexpectedly had a continuation")
				}
				out.NextToken = sdk.String("next-page")
			case 2:
				if sdk.ToString(in.NextToken) != "next-page" {
					t.Fatal("continuation token was not carried over")
				}
			default:
				t.Fatalf("unexpected lookup call %d", calls)
			}
			return out, nil
		}),
	}
	result, err := a.CloudTrail(t.Context(), exampleWindow, func(page []byte) error {
		return ingestion.Parse(t.Context(), bytes.NewReader(page), "identity", func(item ingestion.Item) error {
			if item.Disposition != ingestion.Accepted || item.Record.Kind != domain.Audit {
				t.Fatalf("SDK output was not recognized by intake: %+v", item)
			}
			return nil
		})
	})
	if err != nil || result != (Result{Pages: 2, Records: 2}) {
		t.Fatalf("collection returned %+v, %v", result, err)
	}
}

func TestConfigHistoryEnforcesScopeAndMaximumPages(t *testing.T) {
	item := configtypes.ConfigurationItem{
		AccountId: sdk.String("111122223333"), AwsRegion: sdk.String("us-east-1"),
		Version: sdk.String("1.3"), ConfigurationItemCaptureTime: &exampleWindow.From, ConfigurationStateId: sdk.String("8"),
		ResourceType: configtypes.ResourceType("AWS::EC2::VPC"), ResourceId: sdk.String("vpc-synthetic"),
		Configuration: sdk.String(`{"state":"available"}`), ConfigurationItemStatus: configtypes.ConfigurationItemStatusOk,
		Relationships: []configtypes.Relationship{},
	}
	calls := 0
	a := Adapter{
		account: "111122223333", region: "us-east-1", maxPages: 1,
		config: historyMock(func(_ context.Context, in *configservice.GetResourceConfigHistoryInput) (*configservice.GetResourceConfigHistoryOutput, error) {
			calls++
			if !in.EarlierTime.Equal(exampleWindow.From) || !in.LaterTime.Equal(exampleWindow.To) ||
				in.ResourceType != item.ResourceType || sdk.ToString(in.ResourceId) != "vpc-synthetic" {
				t.Fatalf("wrong selected resource: %+v", in)
			}
			return &configservice.GetResourceConfigHistoryOutput{
				ConfigurationItems: []configtypes.ConfigurationItem{item}, NextToken: sdk.String("more"),
			}, nil
		}),
	}
	emit := func(page []byte) error {
		return ingestion.Parse(t.Context(), bytes.NewReader(page), "", func(i ingestion.Item) error {
			if i.Disposition != ingestion.Accepted || string(i.Record.Configuration) != `{"state":"available"}` || i.Record.Relationships == nil {
				t.Fatalf("SDK page lost case, serialized configuration, or explicit empty relationships: %+v", i)
			}
			return nil
		})
	}
	result, err := a.ResourceHistory(t.Context(), exampleWindow, "AWS::EC2::VPC", "vpc-synthetic", emit)
	if !errors.Is(err, ErrPageLimit) || result != (Result{Pages: 1, Records: 1}) || calls != 1 {
		t.Fatalf("undisclosed or unbounded pagination: %+v, %v, %d calls", result, err, calls)
	}
	item.AccountId = sdk.String("444455556666")
	if _, err := a.ResourceHistory(t.Context(), exampleWindow, "AWS::EC2::VPC", "vpc-synthetic", emit); err == nil {
		t.Fatal("emitted history for a mismatched account")
	}
}
