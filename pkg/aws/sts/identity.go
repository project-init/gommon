package sts

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	gaws "github.com/project-init/gommon/pkg/aws"
)

const defaultIdentityTimeout = 5 * time.Second

// Identity is who the caller's AWS credentials belong to, as STS reports it.
type Identity struct {
	// Account is the 12-digit ID of the account the credentials belong to.
	Account string
	// ARN is the caller's ARN: a user's, or an assumed role's session, such as
	// arn:aws:sts::123456789012:assumed-role/<role>/<session>.
	ARN string
	// UserID is the caller's unique ID.
	UserID string
}

// CallerIdentity returns who the caller's credentials, from gommon's AWS config, belong to. It needs no permission:
// STS answers it for any valid credentials, so an error means the credentials are missing, expired, or invalid, or
// STS cannot be reached. Each call waits at most 5 seconds.
func CallerIdentity(ctx context.Context) (Identity, error) {
	ctx, cancel := context.WithTimeout(ctx, defaultIdentityTimeout)
	defer cancel()

	out, err := sts.NewFromConfig(gaws.GetConfig()).GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return Identity{}, fmt.Errorf("getting the caller's identity: %w", err)
	}
	return Identity{
		Account: aws.ToString(out.Account),
		ARN:     aws.ToString(out.Arn),
		UserID:  aws.ToString(out.UserId),
	}, nil
}
