package ingestion

import (
	"strings"

	"chronos/internal/domain"
)

var supportedTypes = map[string]struct{}{
	"AWS::EC2::Instance":      {},
	"AWS::EC2::SecurityGroup": {},
	"AWS::EC2::VPC":           {},
	"AWS::EC2::Subnet":        {},
	"AWS::S3::Bucket":         {},
	"AWS::IAM::Role":          {},
	"AWS::IAM::User":          {},
	"AWS::IAM::Policy":        {},
	"AWS::RDS::DBInstance":    {},
	"AWS::CloudTrail::Trail":  {},
}

func validAccount(account string) bool {
	return len(account) == 12 && strings.Trim(account, "0123456789") == ""
}

func normalizeRegion(region string) string {
	if region == "aws-global" {
		return "global"
	}
	if len(region) > 64 || strings.Trim(region, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
		return ""
	}
	return region
}

func validIdentifier(id string, maxSize int) bool {
	return len(id) > 0 && len(id) <= maxSize && strings.TrimSpace(id) == id
}

func resourceKey(account, region, resourceType, id string) (domain.ResourceKey, bool) {
	if strings.HasPrefix(resourceType, "AWS::IAM::") {
		region = "global"
	}
	if !validAccount(account) || normalizeRegion(region) == "" || !strings.HasPrefix(resourceType, "AWS::") ||
		!validIdentifier(resourceType, 160) || !validIdentifier(id, 768) {
		return domain.ResourceKey{}, false
	}
	return domain.ResourceKey{Provider: "aws", Account: account, Region: normalizeRegion(region), Type: resourceType, ID: id}, true
}

type arn struct {
	service, account, region, resource string
}

func parseARN(value string) (arn, bool) {
	fields := strings.SplitN(value, ":", 6)
	if len(fields) != 6 || fields[0] != "arn" || (fields[1] != "aws" && !strings.HasPrefix(fields[1], "aws-")) ||
		fields[2] == "" || fields[5] == "" {
		return arn{}, false
	}
	return arn{service: fields[2], region: fields[3], account: fields[4], resource: fields[5]}, true
}

func firstNonempty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
