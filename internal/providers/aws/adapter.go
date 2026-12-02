// Package aws provides explicitly opt-in read-only AWS evidence collection.
package aws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	sdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"
	"github.com/aws/aws-sdk-go-v2/service/configservice"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

const (
	maxPages       = 100
	defaultPages   = 25
	maxWindow      = 7 * 24 * time.Hour
	maxPageBytes   = 64 << 20
	requestTimeout = 20 * time.Second
	fetchTimeout   = 2 * time.Minute
)

var (
	ErrDisabled  = errors.New("AWS collection requires explicit enablement")
	ErrPageLimit = errors.New("AWS response has more pages than the collection limit")
	accountID    = regexp.MustCompile(`^[0-9]{12}$`)
	regionName   = regexp.MustCompile(`^[a-z]{2}-[a-z][a-z0-9-]{1,30}-[1-9][0-9]*$`)
	rolePath     = regexp.MustCompile(`^[A-Za-z0-9_+=,.@/-]{1,512}$`)
	resourceKind = regexp.MustCompile(`^AWS::[A-Za-z0-9]+::[A-Za-z0-9]+$`)
)

type Scope struct {
	Enabled bool
	Account string
	Region  string
	RoleARN string
	// MaxPages bounds requested pages, including empty pages. Zero selects 25.
	MaxPages int
}

type Window struct {
	From time.Time
	To   time.Time
}

type Result struct {
	Pages   int `json:"pages"`
	Records int `json:"records"`
}

type Adapter struct {
	account, region string
	maxPages        int
	trail           cloudtrail.LookupEventsAPIClient
	config          configservice.GetResourceConfigHistoryAPIClient
	trailSpacing    time.Duration
	trailMu         sync.Mutex
	trailReady      time.Time
}

type identityClient interface {
	GetCallerIdentity(context.Context, *sts.GetCallerIdentityInput, ...func(*sts.Options)) (*sts.GetCallerIdentityOutput, error)
}

// Open loads the operator's SDK credentials and verifies the selected account.
// It must only be reached from an explicitly enabled operator action.
func Open(ctx context.Context, scope Scope) (*Adapter, error) {
	if err := validateScope(scope); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion(scope.Region),
		config.WithRetryMode(sdk.RetryModeStandard), config.WithRetryMaxAttempts(3),
		config.WithHTTPClient(newBoundedHTTPClient()))
	if err != nil {
		return nil, fmt.Errorf("load AWS credentials and configuration: %w", err)
	}
	newSTS := func(cfg sdk.Config) *sts.Client {
		return sts.NewFromConfig(cfg, func(o *sts.Options) { o.BaseEndpoint = nil })
	}
	if scope.RoleARN != "" {
		provider := stscreds.NewAssumeRoleProvider(newSTS(cfg), scope.RoleARN, func(o *stscreds.AssumeRoleOptions) {
			o.RoleSessionName = "chronos-readonly-evidence"
		})
		cfg.Credentials = sdk.NewCredentialsCache(provider)
	}
	if err := verifyIdentity(ctx, newSTS(cfg), scope.Account); err != nil {
		return nil, err
	}
	if scope.MaxPages == 0 {
		scope.MaxPages = defaultPages
	}
	return &Adapter{
		account: scope.Account, region: scope.Region, maxPages: scope.MaxPages,
		trail:        cloudtrail.NewFromConfig(cfg, func(o *cloudtrail.Options) { o.BaseEndpoint = nil }),
		config:       configservice.NewFromConfig(cfg, func(o *configservice.Options) { o.BaseEndpoint = nil }),
		trailSpacing: 550 * time.Millisecond,
	}, nil
}

func validateScope(scope Scope) error {
	if !scope.Enabled {
		return ErrDisabled
	}
	if !accountID.MatchString(scope.Account) || len(scope.Region) > 64 || !regionName.MatchString(scope.Region) ||
		scope.MaxPages < 0 || scope.MaxPages > maxPages {
		return errors.New("AWS collection requires a 12-digit account, explicit region and at most 100 pages")
	}
	if scope.RoleARN == "" {
		return nil
	}
	partition := "aws"
	switch {
	case strings.HasPrefix(scope.Region, "cn-"):
		partition = "aws-cn"
	case strings.HasPrefix(scope.Region, "us-gov-"):
		partition = "aws-us-gov"
	}
	prefix := "arn:" + partition + ":iam::" + scope.Account + ":role/"
	path, ok := strings.CutPrefix(scope.RoleARN, prefix)
	if !ok || !rolePath.MatchString(path) || strings.HasSuffix(path, "/") {
		return errors.New("expected a role ARN in the selected AWS partition and account")
	}
	return nil
}

func verifyIdentity(ctx context.Context, client identityClient, account string) error {
	ident, err := client.GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return fmt.Errorf("verify AWS caller account: %w", err)
	}
	if ident == nil || sdk.ToString(ident.Account) != account {
		return errors.New("AWS caller identity does not match the selected account")
	}
	return nil
}

func (w Window) validate() error {
	if w.From.IsZero() || !w.From.Before(w.To) || w.To.Sub(w.From) > maxWindow {
		return errors.New("select a nonempty UTC time range of at most seven days")
	}
	return nil
}

type page struct {
	payload any
	count   int
	next    *string
}

func (a *Adapter) walk(ctx context.Context, fetch func(*string) (page, error), emit func([]byte) error) (Result, error) {
	var result Result
	var token *string
	seen := make(map[string]struct{}, a.maxPages)
	for i := 0; i < a.maxPages; i++ {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		p, err := fetch(token)
		if err != nil {
			return result, err
		}
		if p.count > 0 {
			data, err := json.Marshal(p.payload)
			if err != nil {
				return result, err
			}
			if len(data) > maxPageBytes {
				return result, errors.New("AWS evidence page exceeds the local byte limit")
			}
			if err := emit(data); err != nil {
				return result, err
			}
			result.Pages++
			result.Records += p.count
		}
		next := sdk.ToString(p.next)
		if next == "" {
			return result, nil
		}
		if _, repeated := seen[next]; repeated {
			return result, errors.New("AWS returned a repeated pagination token")
		}
		seen[next] = struct{}{}
		token = p.next
	}
	return result, ErrPageLimit
}

func (a *Adapter) throttleTrail(ctx context.Context) error {
	a.trailMu.Lock()
	now := time.Now()
	ready := a.trailReady
	if ready.Before(now) {
		ready = now
	}
	a.trailReady = ready.Add(a.trailSpacing)
	a.trailMu.Unlock()

	delay := time.Until(ready)
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return ctx.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}
