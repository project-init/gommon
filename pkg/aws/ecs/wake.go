package ecs

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/retry"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	gaws "github.com/project-init/gommon/pkg/aws"
	gerror "github.com/project-init/gommon/pkg/errors"
)

const (
	defaultWakeTimeout          = 5 * time.Second
	defaultWakeMaxRetryAttempts = 3
)

type wakeAPI interface {
	DescribeServices(ctx context.Context, params *ecs.DescribeServicesInput, optFns ...func(*ecs.Options)) (*ecs.DescribeServicesOutput, error)
	UpdateService(ctx context.Context, params *ecs.UpdateServiceInput, optFns ...func(*ecs.Options)) (*ecs.UpdateServiceOutput, error)
}

// Waker raises an ECS service's desired count to 1 when the service is stopped.
type Waker struct {
	api     wakeAPI
	timeout time.Duration
}

// NewWaker builds a waker. timeout is the deadline for each ECS call.
// maxRetryAttempts is passed to the SDK as MaxAttempts, which counts the first attempt.
func NewWaker(timeout time.Duration, maxRetryAttempts int) (*Waker, error) {
	if timeout <= 0 {
		return nil, fmt.Errorf("%w: timeout must be greater than 0", gerror.ErrBadRequest)
	}
	if maxRetryAttempts < 1 {
		return nil, fmt.Errorf("%w: maxRetryAttempts must be greater than 0", gerror.ErrBadRequest)
	}

	api := ecs.NewFromConfig(gaws.GetConfig(), func(opts *ecs.Options) {
		opts.Retryer = retry.NewStandard(func(standardOptions *retry.StandardOptions) {
			standardOptions.MaxAttempts = maxRetryAttempts
		})
	})
	return &Waker{api: api, timeout: timeout}, nil
}

// DefaultWaker builds a waker with a 5 second timeout and 3 total attempts.
func DefaultWaker() (*Waker, error) {
	return NewWaker(defaultWakeTimeout, defaultWakeMaxRetryAttempts)
}

// Wake sets the desired count of service in cluster to 1 when it is 0, and makes no change when it
// is above 0. It reports whether it changed the count.
func (w *Waker) Wake(ctx context.Context, cluster, service string) (bool, error) {
	if cluster == "" {
		return false, fmt.Errorf("%w: cluster is required", gerror.ErrBadRequest)
	}
	if service == "" {
		return false, fmt.Errorf("%w: service is required", gerror.ErrBadRequest)
	}

	ctx, cancel := context.WithTimeout(ctx, w.timeout)
	defer cancel()

	described, err := w.api.DescribeServices(ctx, &ecs.DescribeServicesInput{
		Cluster:  aws.String(cluster),
		Services: []string{service},
	})
	if err != nil {
		return false, fmt.Errorf("%w: describe service %s in %s", err, service, cluster)
	}
	if described == nil || len(described.Services) == 0 {
		return false, fmt.Errorf("ecs: service %s in %s not found", service, cluster)
	}
	if desired := described.Services[0].DesiredCount; desired > 0 {
		return false, nil
	}

	_, err = w.api.UpdateService(ctx, &ecs.UpdateServiceInput{
		Cluster:      aws.String(cluster),
		Service:      aws.String(service),
		DesiredCount: aws.Int32(1),
	})
	if err != nil {
		return false, fmt.Errorf("%w: update service %s in %s", err, service, cluster)
	}
	return true, nil
}
