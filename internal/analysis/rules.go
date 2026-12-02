// Package analysis evaluates historical configuration and explains differences.
package analysis

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"

	"chronos/internal/domain"
	"chronos/internal/jsonvalue"
)

const (
	pass          = "pass"
	fail          = "fail"
	unknown       = "unknown"
	notApplicable = "not_applicable"
)

type Finding struct {
	ID                 string             `json:"id"`
	RuleID             string             `json:"ruleId"`
	Version            int                `json:"version"`
	Evaluation         string             `json:"evaluation"`
	Name               string             `json:"name"`
	Description        string             `json:"description"`
	Severity           string             `json:"severity"`
	Outcome            string             `json:"outcome"`
	Detail             string             `json:"detail"`
	Resource           domain.ResourceKey `json:"resource"`
	ResourceID         string             `json:"resourceId"`
	Provenance         string             `json:"provenance"`
	Evidence           []domain.Ref       `json:"evidence"`
	RequiredAttributes []string           `json:"requiredAttributes"`
	Documentation      string             `json:"documentation"`
	Remediation        string             `json:"remediation"`
}

type configInput struct {
	config        map[string]any
	supplementary map[string]any
}

type rule struct {
	id, name, resourceType, severity        string
	description, documentation, remediation string
	version                                 int
	requires                                []string
	evaluate                                func(configInput) (string, string)
}

var rules = []rule{
	{
		version: 1,
		id:      "s3-public-access-block", name: "S3 bucket public access protection", resourceType: "AWS::S3::Bucket", severity: "high",
		description:   "Evaluates the four recorded bucket-level public access protections.",
		requires:      []string{"supplementary.PublicAccessBlockConfiguration.blockPublicAcls", "supplementary.PublicAccessBlockConfiguration.ignorePublicAcls", "supplementary.PublicAccessBlockConfiguration.blockPublicPolicy", "supplementary.PublicAccessBlockConfiguration.restrictPublicBuckets"},
		documentation: "https://docs.aws.amazon.com/AmazonS3/latest/userguide/access-control-block-public-access.html",
		remediation:   "Review whether the bucket should enforce all four S3 Block Public Access settings.",
		evaluate:      checkPublicAccessBlock,
	},
	{
		version: 1,
		id:      "s3-default-encryption", name: "S3 bucket default encryption record", resourceType: "AWS::S3::Bucket", severity: "medium",
		description:   "Evaluates the explicitly recorded bucket default server-side encryption settings.",
		requires:      []string{"supplementary.ServerSideEncryptionConfiguration.rules[].applyServerSideEncryptionByDefault.sseAlgorithm"},
		documentation: "https://docs.aws.amazon.com/AmazonS3/latest/userguide/default-bucket-encryption.html",
		remediation:   "Review the bucket's server-side encryption policy and retain a current configuration item.",
		evaluate:      checkS3Encryption,
	},
	{
		version: 1,
		id:      "sg-sensitive-world-ingress", name: "Unrestricted sensitive ingress", resourceType: "AWS::EC2::SecurityGroup", severity: "high",
		description:   "Checks recorded internet-wide CIDRs for all protocols or TCP ports 22, 1433, 1521, 3306, 3389, 5432, 6379 and 27017.",
		requires:      []string{"configuration.ipPermissions[].ipProtocol", "configuration.ipPermissions[].fromPort/toPort for TCP", "configuration.ipPermissions[].ipRanges/ipv4Ranges and ipv6Ranges for eligible permissions"},
		documentation: "https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/security-group-rules.html",
		remediation:   "Review the recorded ingress rule and scope administrative or database access to approved networks.",
		evaluate:      checkSGIngress,
	},
	{
		version: 1,
		id:      "ec2-imdsv2", name: "EC2 metadata token requirement", resourceType: "AWS::EC2::Instance", severity: "medium",
		description:   "Evaluates the recorded metadata endpoint status and whether HTTP tokens are required.",
		requires:      []string{"configuration.metadataOptions.httpTokens, or an explicitly disabled endpoint"},
		documentation: "https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/configuring-instance-metadata-options.html",
		remediation:   "Review metadata service settings and require IMDSv2 when the endpoint is needed.",
		evaluate:      checkIMDS,
	},
	{
		version: 1,
		id:      "rds-public-access", name: "RDS recorded public access", resourceType: "AWS::RDS::DBInstance", severity: "high",
		description:   "Checks the database instance's recorded public-access flag.",
		requires:      []string{"configuration.publiclyAccessible"},
		documentation: "https://docs.aws.amazon.com/AmazonRDS/latest/UserGuide/USER_VPC.html",
		remediation:   "Review whether the database needs a public address and apply appropriate network boundaries.",
		evaluate:      booleanFlag("publiclyAccessible", false),
	},
	{
		version: 1,
		id:      "rds-encryption", name: "RDS recorded storage encryption", resourceType: "AWS::RDS::DBInstance", severity: "medium",
		description:   "Checks the database instance's recorded storage-encryption flag.",
		requires:      []string{"configuration.storageEncrypted"},
		documentation: "https://docs.aws.amazon.com/AmazonRDS/latest/UserGuide/Overview.Encryption.html",
		remediation:   "Review the approved migration options for encrypted storage.",
		evaluate:      booleanFlag("storageEncrypted", true),
	},
	{
		version: 1,
		id:      "iam-broad-action", name: "IAM supported action wildcards", resourceType: "AWS::IAM::Policy", severity: "medium",
		description:   "Looks for Allow statements with all actions or all actions for one service in a recorded policy document.",
		requires:      []string{"configuration.policyDocument or default policy version", "Policy Statement[].Effect/Action/Resource"},
		documentation: "https://docs.aws.amazon.com/config/latest/developerguide/iam-policy-no-statements-with-full-access.html",
		remediation:   "Review policy statements for narrower action grants consistent with intended access.",
		evaluate:      checkIAMWildcard,
	},
	{
		version: 1,
		id:      "cloudtrail-logging", name: "CloudTrail recorded logging status", resourceType: "AWS::CloudTrail::Trail", severity: "high",
		description:   "Checks observed trail logging status when an explicit status field is available.",
		requires:      []string{"configuration.isLogging or supplementary.TrailStatus.IsLogging"},
		documentation: "https://docs.aws.amazon.com/awscloudtrail/latest/APIReference/API_GetTrailStatus.html",
		remediation:   "Review the logging status and delivery history for the trail.",
		evaluate:      checkTrailLogging,
	},
	{
		version: 1,
		id:      "cloudtrail-log-validation", name: "CloudTrail recorded log validation", resourceType: "AWS::CloudTrail::Trail", severity: "medium",
		description:   "Checks whether the observed trail is configured to produce log-file validation digests.",
		requires:      []string{"configuration.logFileValidationEnabled"},
		documentation: "https://docs.aws.amazon.com/awscloudtrail/latest/userguide/cloudtrail-log-file-validation-intro.html",
		remediation:   "Review the trail's log-file validation setting and digest delivery history.",
		evaluate:      booleanFlag("logFileValidationEnabled", true),
	},
}

var rulesByType = func() map[string][]rule {
	out := make(map[string][]rule)
	for _, r := range rules {
		out[r.resourceType] = append(out[r.resourceType], r)
	}
	return out
}()

// Findings evaluates only rules applicable to the named resource type. Each
// result pins the rule version and the evidence quality of the selected state.
func Findings(snapshot domain.Snapshot) []Finding {
	result := make([]Finding, 0)
	for _, state := range snapshot.Resources {
		result = append(result, runRules(state)...)
	}
	slices.SortFunc(result, func(a, b Finding) int {
		return cmp.Or(cmp.Compare(a.ResourceID, b.ResourceID), cmp.Compare(a.RuleID, b.RuleID))
	})
	return result
}

func runRules(state domain.ResourceState) []Finding {
	specs := rulesByType[state.Key.Type]
	if len(specs) == 0 {
		return nil
	}
	result := make([]Finding, 0, len(specs))
	resourceID := state.Key.Key()
	evaluable := state.Status == "present" && (state.Provenance == "observed" || state.Provenance == "last_known" || state.Provenance == "derived")
	var input configInput
	if evaluable {
		input = configInput{config: object(state.Configuration), supplementary: object(state.Supplementary)}
	}
	for _, r := range specs {
		outcome, detail := unknown, "The available evidence does not establish the required resource state."
		switch {
		case state.Status == "deleted":
			outcome, detail = notApplicable, "The eligible state reports deletion."
		case evaluable:
			outcome, detail = r.evaluate(input)
		}
		id := sha256.Sum256([]byte(resourceID + "/" + r.id))
		result = append(result, Finding{
			ID: hex.EncodeToString(id[:]), RuleID: r.id, Version: r.version, Evaluation: "reevaluated", Name: r.name, Description: r.description,
			Severity: r.severity, Outcome: outcome, Detail: detail, Resource: state.Key, ResourceID: resourceID,
			Provenance: state.Provenance, Evidence: state.Evidence, RequiredAttributes: r.requires,
			Documentation: r.documentation, Remediation: r.remediation,
		})
	}
	return result
}

func object(raw json.RawMessage) map[string]any {
	value, err := jsonvalue.Decode(raw)
	if err != nil {
		return nil
	}
	result, _ := value.(map[string]any)
	return result
}

func decodedObject(value any) map[string]any {
	if s, ok := value.(string); ok {
		// A serialized supplementary field or policy may contain an object.
		decoded, err := jsonvalue.DecodeUnique(json.RawMessage(s))
		if err != nil {
			return nil
		}
		value = decoded
	}
	result, _ := value.(map[string]any)
	return result
}

func booleanFlag(field string, want bool) func(configInput) (string, string) {
	return func(input configInput) (string, string) {
		return flag(input.config[field], want)
	}
}

func flag(value any, want bool) (string, string) {
	have, ok := value.(bool)
	if !ok {
		return unknown, "The required Boolean field was absent or invalid."
	}
	if have == want {
		return pass, "The recorded flag satisfies this rule."
	}
	return fail, "The recorded flag shows the adverse configuration."
}

func checkPublicAccessBlock(input configInput) (string, string) {
	settings := decodedObject(input.supplementary["PublicAccessBlockConfiguration"])
	if settings == nil {
		settings = decodedObject(input.config["publicAccessBlockConfiguration"])
	}
	all, full := true, true
	for _, field := range []string{"blockPublicAcls", "ignorePublicAcls", "blockPublicPolicy", "restrictPublicBuckets"} {
		flag, ok := settings[field].(bool)
		all, full = all && flag, full && ok
	}
	switch {
	case !full:
		return unknown, "The capture does not establish all four bucket-level protection settings."
	case all:
		return pass, "All four recorded bucket-level protection settings are enabled."
	default:
		return fail, "At least one recorded bucket-level protection setting is disabled."
	}
}

func checkS3Encryption(input configInput) (string, string) {
	settings := decodedObject(input.supplementary["ServerSideEncryptionConfiguration"])
	if settings == nil {
		settings = decodedObject(input.config["serverSideEncryptionConfiguration"])
	}
	configured, ok := settings["rules"].([]any)
	if !ok {
		return unknown, "No recognizable default encryption rule list was captured."
	}
	if len(configured) == 0 {
		return fail, "The capture explicitly contains an empty default encryption rule list."
	}
	for _, item := range configured {
		r := decodedObject(item)
		encryption := decodedObject(r["applyServerSideEncryptionByDefault"])
		switch encryption["sseAlgorithm"] {
		case "AES256", "aws:kms", "aws:kms:dsse":
		default:
			return unknown, "The capture contains an absent or unsupported encryption algorithm."
		}
	}
	return pass, "The capture records an explicit server-side encryption algorithm."
}

func checkIMDS(input configInput) (string, string) {
	options := decodedObject(input.config["metadataOptions"])
	if options["httpEndpoint"] == "disabled" {
		return pass, "The instance metadata endpoint is recorded as disabled."
	}
	switch options["httpTokens"] {
	case "required":
		return pass, "The capture records a requirement for metadata session tokens."
	case "optional":
		return fail, "The capture permits requests without metadata session tokens."
	default:
		return unknown, "No supported token requirement was captured."
	}
}

func checkTrailLogging(input configInput) (string, string) {
	if value, exists := input.config["isLogging"]; exists {
		return flag(value, true)
	}
	status := decodedObject(input.supplementary["TrailStatus"])
	return flag(status["IsLogging"], true)
}
