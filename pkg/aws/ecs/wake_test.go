//go:build unit

package ecs

import (
	"context"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	"github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeWakeAPI struct {
	desired      int32
	found        bool
	describeErr  error
	updateCalls  int
	updateCount  int32
	updateTarget string
}

func (f *fakeWakeAPI) DescribeServices(_ context.Context, _ *ecs.DescribeServicesInput, _ ...func(*ecs.Options)) (*ecs.DescribeServicesOutput, error) {
	if f.describeErr != nil {
		return nil, f.describeErr
	}
	if !f.found {
		return &ecs.DescribeServicesOutput{}, nil
	}
	return &ecs.DescribeServicesOutput{Services: []types.Service{{DesiredCount: f.desired}}}, nil
}

func (f *fakeWakeAPI) UpdateService(_ context.Context, in *ecs.UpdateServiceInput, _ ...func(*ecs.Options)) (*ecs.UpdateServiceOutput, error) {
	f.updateCalls++
	f.updateCount = aws.ToInt32(in.DesiredCount)
	f.updateTarget = aws.ToString(in.Service)
	return &ecs.UpdateServiceOutput{}, nil
}

func TestWake_ZeroDesiredSetsOne(t *testing.T) {
	t.Parallel()

	api := &fakeWakeAPI{found: true, desired: 0}
	w := &Waker{api: api, timeout: time.Second}

	woke, err := w.Wake(t.Context(), "cluster", "worker")
	require.NoError(t, err)
	assert.True(t, woke)
	assert.Equal(t, 1, api.updateCalls)
	assert.Equal(t, int32(1), api.updateCount)
	assert.Equal(t, "worker", api.updateTarget)
}

func TestWake_AboveZeroLeavesServiceAlone(t *testing.T) {
	t.Parallel()

	api := &fakeWakeAPI{found: true, desired: 2}
	w := &Waker{api: api, timeout: time.Second}

	woke, err := w.Wake(t.Context(), "cluster", "worker")
	require.NoError(t, err)
	assert.False(t, woke)
	assert.Equal(t, 0, api.updateCalls)
}

func TestWake_MissingServiceIsError(t *testing.T) {
	t.Parallel()

	api := &fakeWakeAPI{found: false}
	w := &Waker{api: api, timeout: time.Second}

	_, err := w.Wake(t.Context(), "cluster", "worker")
	require.Error(t, err)
	assert.Equal(t, 0, api.updateCalls)
}

func TestWake_RequiresClusterAndService(t *testing.T) {
	t.Parallel()

	w := &Waker{api: &fakeWakeAPI{found: true}, timeout: time.Second}

	_, err := w.Wake(t.Context(), "", "worker")
	require.Error(t, err)

	_, err = w.Wake(t.Context(), "cluster", "")
	require.Error(t, err)
}
