package aws

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	sdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"
	trailtypes "github.com/aws/aws-sdk-go-v2/service/cloudtrail/types"
	"github.com/aws/aws-sdk-go-v2/service/configservice"
	configtypes "github.com/aws/aws-sdk-go-v2/service/configservice/types"
)

func (a *Adapter) CloudTrail(ctx context.Context, window Window, emit func([]byte) error) (Result, error) {
	if err := window.validate(); err != nil {
		return Result{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	from, to := window.From.UTC(), window.To.UTC()
	return a.walk(ctx, func(token *string) (page, error) {
		if err := a.throttleTrail(ctx); err != nil {
			return page{}, err
		}
		output, err := a.trail.LookupEvents(ctx, &cloudtrail.LookupEventsInput{
			StartTime: &from, EndTime: &to, NextToken: token, MaxResults: sdk.Int32(25),
		})
		if err != nil {
			return page{}, fmt.Errorf("read CloudTrail event history: %w", err)
		}
		return page{
			payload: struct {
				Events []trailtypes.Event `json:"Events"`
			}{Events: output.Events},
			count: len(output.Events), next: output.NextToken,
		}, nil
	}, emit)
}

func (a *Adapter) ResourceHistory(ctx context.Context, window Window, resourceType, resourceID string, emit func([]byte) error) (Result, error) {
	if err := window.validate(); err != nil {
		return Result{}, err
	}
	if !resourceKind.MatchString(resourceType) || resourceID == "" || len(resourceID) > 768 ||
		strings.TrimSpace(resourceID) != resourceID || strings.ContainsRune(resourceID, 0) {
		return Result{}, errors.New("AWS Config collection requires one explicit resource type and identifier")
	}
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	from, to := window.From.UTC(), window.To.UTC()
	return a.walk(ctx, func(token *string) (page, error) {
		output, err := a.config.GetResourceConfigHistory(ctx, &configservice.GetResourceConfigHistoryInput{
			EarlierTime: &from, LaterTime: &to, NextToken: token, Limit: 25,
			ResourceType: configtypes.ResourceType(resourceType), ResourceId: &resourceID,
			ChronologicalOrder: configtypes.ChronologicalOrderForward,
		})
		if err != nil {
			return page{}, fmt.Errorf("read AWS Config resource history: %w", err)
		}
		rows := make([]configItem, 0, len(output.ConfigurationItems))
		for _, item := range output.ConfigurationItems {
			if err := a.checkConfigScope(item, resourceType, resourceID); err != nil {
				return page{}, err
			}
			rows = append(rows, wireConfig(item))
		}
		return page{
			payload: struct {
				Items []configItem `json:"configurationItems"`
			}{Items: rows},
			count: len(rows), next: output.NextToken,
		}, nil
	}, emit)
}

func (a *Adapter) checkConfigScope(item configtypes.ConfigurationItem, resourceType, resourceID string) error {
	account, region, id := sdk.ToString(item.AccountId), sdk.ToString(item.AwsRegion), sdk.ToString(item.ResourceId)
	global := (region == "global" || region == "aws-global") && strings.HasPrefix(resourceType, "AWS::IAM::")
	if account != "" && account != a.account || region != "" && region != a.region && !global ||
		id != "" && id != resourceID || item.ResourceType != "" && string(item.ResourceType) != resourceType {
		return errors.New("AWS Config response contains a resource outside the requested scope")
	}
	return nil
}

// SDK model field names differ from AWS Config's JSON response. Preserve
// explicit empty arrays and missing fields distinctly for evidence consumers.
type configItem struct {
	AccountID     *string                             `json:"accountId,omitempty"`
	ARN           *string                             `json:"arn,omitempty"`
	Zone          *string                             `json:"availabilityZone,omitempty"`
	Region        *string                             `json:"awsRegion,omitempty"`
	Configuration *string                             `json:"configuration,omitempty"`
	Capture       *time.Time                          `json:"configurationItemCaptureTime,omitempty"`
	Delivery      *time.Time                          `json:"configurationItemDeliveryTime,omitempty"`
	MD5           *string                             `json:"configurationItemMD5Hash,omitempty"`
	Status        configtypes.ConfigurationItemStatus `json:"configurationItemStatus,omitempty"`
	StateID       *string                             `json:"configurationStateId,omitempty"`
	Frequency     configtypes.RecordingFrequency      `json:"recordingFrequency,omitempty"`
	Events        []string                            `json:"relatedEvents,omitzero"`
	Relations     []configRelationship                `json:"relationships,omitzero"`
	Created       *time.Time                          `json:"resourceCreationTime,omitempty"`
	ResourceID    *string                             `json:"resourceId,omitempty"`
	ResourceName  *string                             `json:"resourceName,omitempty"`
	ResourceType  configtypes.ResourceType            `json:"resourceType,omitempty"`
	Supplementary map[string]string                   `json:"supplementaryConfiguration,omitzero"`
	Tags          map[string]string                   `json:"tags,omitzero"`
	Version       *string                             `json:"version,omitempty"`
}

type configRelationship struct {
	Name         *string                  `json:"relationshipName,omitempty"`
	ResourceID   *string                  `json:"resourceId,omitempty"`
	ResourceName *string                  `json:"resourceName,omitempty"`
	ResourceType configtypes.ResourceType `json:"resourceType,omitempty"`
}

func wireConfig(v configtypes.ConfigurationItem) configItem {
	var relationships []configRelationship
	if v.Relationships != nil {
		relationships = make([]configRelationship, 0, len(v.Relationships))
		for _, rel := range v.Relationships {
			relationships = append(relationships, configRelationship{
				Name: rel.RelationshipName, ResourceID: rel.ResourceId, ResourceName: rel.ResourceName, ResourceType: rel.ResourceType,
			})
		}
	}
	return configItem{
		AccountID: v.AccountId, ARN: v.Arn, Zone: v.AvailabilityZone, Region: v.AwsRegion,
		Configuration: v.Configuration, Capture: v.ConfigurationItemCaptureTime, Delivery: v.ConfigurationItemDeliveryTime,
		MD5: v.ConfigurationItemMD5Hash, Status: v.ConfigurationItemStatus, StateID: v.ConfigurationStateId,
		Frequency: v.RecordingFrequency, Events: v.RelatedEvents, Relations: relationships, Created: v.ResourceCreationTime,
		ResourceID: v.ResourceId, ResourceName: v.ResourceName, ResourceType: v.ResourceType,
		Supplementary: v.SupplementaryConfiguration, Tags: v.Tags, Version: v.Version,
	}
}
