package sts

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/retry"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	gaws "github.com/project-init/gommon/pkg/aws"
	gerror "github.com/project-init/gommon/pkg/errors"
)

const (
	defaultAssumeTimeout          = 5 * time.Second
	defaultAssumeMaxRetryAttempts = 3
)

type assumeAPI interface {
	AssumeRole(ctx context.Context, params *sts.AssumeRoleInput, optFns ...func(*sts.Options)) (*sts.AssumeRoleOutput, error)
}

// Credentials are temporary credentials for an assumed role. They stop working at Expires and cannot
// be revoked before then.
type Credentials struct {
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
	Expires         time.Time
}

// Assumer assumes IAM roles with the caller's own credentials.
type Assumer struct {
	api     assumeAPI
	timeout time.Duration
}

// NewAssumer builds an assumer. timeout is the deadline for each AssumeRole call.
// maxRetryAttempts is passed to the SDK as MaxAttempts, which counts the first attempt.
func NewAssumer(timeout time.Duration, maxRetryAttempts int) (*Assumer, error) {
	if timeout <= 0 {
		return nil, fmt.Errorf("%w: timeout must be greater than 0", gerror.ErrBadRequest)
	}
	if maxRetryAttempts < 1 {
		return nil, fmt.Errorf("%w: maxRetryAttempts must be greater than 0", gerror.ErrBadRequest)
	}

	api := sts.NewFromConfig(gaws.GetConfig(), func(opts *sts.Options) {
		opts.Retryer = retry.NewStandard(func(standardOptions *retry.StandardOptions) {
			standardOptions.MaxAttempts = maxRetryAttempts
		})
	})
	return &Assumer{api: api, timeout: timeout}, nil
}

// DefaultAssumer builds an assumer with a 5 second timeout and 3 total attempts.
func DefaultAssumer() (*Assumer, error) {
	return NewAssumer(defaultAssumeTimeout, defaultAssumeMaxRetryAttempts)
}

// AssumeRole returns credentials for roleARN that last for duration. sessionName names the session in
// CloudTrail and in the role's assumed-role ARN. STS takes 2 to 64 characters of letters, digits, and
// +=,.@-, and a duration from 15 minutes to the role's maximum session duration, at most an hour when
// the caller's own credentials come from an assumed role.
func (a *Assumer) AssumeRole(ctx context.Context, roleARN, sessionName string, duration time.Duration) (Credentials, error) {
	if roleARN == "" {
		return Credentials{}, fmt.Errorf("%w: roleARN is required", gerror.ErrBadRequest)
	}
	if sessionName == "" {
		return Credentials{}, fmt.Errorf("%w: sessionName is required", gerror.ErrBadRequest)
	}
	if duration <= 0 {
		return Credentials{}, fmt.Errorf("%w: duration must be greater than 0", gerror.ErrBadRequest)
	}

	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()

	out, err := a.api.AssumeRole(ctx, &sts.AssumeRoleInput{
		RoleArn:         aws.String(roleARN),
		RoleSessionName: aws.String(sessionName),
		DurationSeconds: aws.Int32(int32(duration / time.Second)),
	})
	if err != nil {
		return Credentials{}, fmt.Errorf("%w: assume role %s", err, roleARN)
	}
	if out == nil || out.Credentials == nil {
		return Credentials{}, fmt.Errorf("sts: assume role %s returned no credentials", roleARN)
	}
	return Credentials{
		AccessKeyID:     aws.ToString(out.Credentials.AccessKeyId),
		SecretAccessKey: aws.ToString(out.Credentials.SecretAccessKey),
		SessionToken:    aws.ToString(out.Credentials.SessionToken),
		Expires:         aws.ToTime(out.Credentials.Expiration),
	}, nil
}
