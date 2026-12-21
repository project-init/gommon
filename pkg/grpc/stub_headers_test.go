package grpc

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

func Test_GetStubHashWithHeaders(t *testing.T) {
	body := []byte(`{"b": 2, "a": 1}`)
	bodyOnly, err := GetStubHash(body)
	require.NoError(t, err)

	hash := func(headers map[string][]string) string {
		t.Helper()
		h, err := GetStubHashWithHeaders(body, headers)
		require.NoError(t, err)
		return h
	}

	t.Run("no headers matches the body-only hash", func(t *testing.T) {
		assert.Equal(t, bodyOnly, hash(nil))
		assert.Equal(t, bodyOnly, hash(map[string][]string{}))
		assert.Equal(t, bodyOnly, hash(map[string][]string{"authorization": nil}))
	})

	t.Run("existing body-only hash is unchanged", func(t *testing.T) {
		h, err := GetStubHash([]byte(`{}`))
		require.NoError(t, err)
		assert.Equal(t, "99914b932bd37a50b983c5e7c90ae93b", h)
	})

	t.Run("headers change the hash", func(t *testing.T) {
		assert.NotEqual(t, bodyOnly, hash(map[string][]string{"authorization": {"Bearer a"}}))
	})

	t.Run("different header values give different hashes", func(t *testing.T) {
		assert.NotEqual(t,
			hash(map[string][]string{"authorization": {"Bearer a"}}),
			hash(map[string][]string{"authorization": {"Bearer b"}}),
		)
	})

	t.Run("header keys are case-insensitive", func(t *testing.T) {
		assert.Equal(t,
			hash(map[string][]string{"authorization": {"Bearer a"}}),
			hash(map[string][]string{"Authorization": {"Bearer a"}}),
		)
	})

	t.Run("hash does not depend on header map order", func(t *testing.T) {
		for range 20 {
			assert.Equal(t,
				hash(map[string][]string{"authorization": {"Bearer a"}, "x-tenant": {"t1"}}),
				hash(map[string][]string{"x-tenant": {"t1"}, "authorization": {"Bearer a"}}),
			)
		}
	})

	t.Run("invalid body is an error", func(t *testing.T) {
		_, err := GetStubHashWithHeaders([]byte(`not json`), map[string][]string{"authorization": {"a"}})
		assert.Error(t, err)
	})
}

func Test_Stubbed_HeaderKeys(t *testing.T) {
	newMiddleware := func(t *testing.T) (*Middleware, string) {
		t.Helper()
		baseDir := t.TempDir()
		m := NewMiddleware(map[string]func() proto.Message{
			fakeFullMethod: func() proto.Message { return &wrapperspb.StringValue{} },
		}, baseDir)
		return m, baseDir
	}

	invoke := func(t *testing.T, m *Middleware, md metadata.MD) (any, error) {
		t.Helper()
		ctx := context.Background()
		if md != nil {
			ctx = metadata.NewIncomingContext(ctx, md)
		}
		handler := func(ctx context.Context, r any) (any, error) {
			t.Fatalf("handler should not be called on the stubbed path")
			return nil, nil
		}
		return m.Stubbed()(ctx, &emptypb.Empty{}, &grpc.UnaryServerInfo{FullMethod: fakeFullMethod}, handler)
	}

	writeFixture := func(t *testing.T, baseDir string, headers map[string][]string, value string) {
		t.Helper()
		require.NoError(t, WriteStubFileWithHeaders(&emptypb.Empty{}, wrapperspb.String(value), nil, headers, fixtureDir(t, baseDir)))
	}

	t.Run("same body, different auth headers, get different stubs", func(t *testing.T) {
		m, baseDir := newMiddleware(t)
		m.WithHeaderKeys("Authorization")
		writeFixture(t, baseDir, map[string][]string{"authorization": {"Bearer user-a"}}, "user-a")
		writeFixture(t, baseDir, map[string][]string{"authorization": {"Bearer user-b"}}, "user-b")

		resp, err := invoke(t, m, metadata.Pairs("authorization", "Bearer user-a"))
		require.NoError(t, err)
		assert.Equal(t, "user-a", resp.(*wrapperspb.StringValue).GetValue())

		resp, err = invoke(t, m, metadata.Pairs("authorization", "Bearer user-b"))
		require.NoError(t, err)
		assert.Equal(t, "user-b", resp.(*wrapperspb.StringValue).GetValue())
	})

	t.Run("headers that are not configured are ignored", func(t *testing.T) {
		m, baseDir := newMiddleware(t)
		m.WithHeaderKeys("authorization")
		writeFixture(t, baseDir, map[string][]string{"authorization": {"Bearer user-a"}}, "user-a")

		resp, err := invoke(t, m, metadata.Pairs("authorization", "Bearer user-a", "user-agent", "grpc-go", "x-request-id", "123"))
		require.NoError(t, err)
		assert.Equal(t, "user-a", resp.(*wrapperspb.StringValue).GetValue())
	})

	t.Run("unknown header value is not found", func(t *testing.T) {
		m, baseDir := newMiddleware(t)
		m.WithHeaderKeys("authorization")
		writeFixture(t, baseDir, map[string][]string{"authorization": {"Bearer user-a"}}, "user-a")

		_, err := invoke(t, m, metadata.Pairs("authorization", "Bearer someone-else"))
		assert.Equal(t, codes.NotFound, status.Code(err))
	})

	t.Run("configured header missing from the request falls back to the body-only stub", func(t *testing.T) {
		m, baseDir := newMiddleware(t)
		m.WithHeaderKeys("authorization")
		writeFixture(t, baseDir, nil, "anonymous")

		resp, err := invoke(t, m, nil)
		require.NoError(t, err)
		assert.Equal(t, "anonymous", resp.(*wrapperspb.StringValue).GetValue())
	})

	t.Run("without header keys, headers do not affect the hash", func(t *testing.T) {
		m, baseDir := newMiddleware(t)
		require.NoError(t, WriteStubFile(&emptypb.Empty{}, wrapperspb.String("body-only"), nil, fixtureDir(t, baseDir)))

		resp, err := invoke(t, m, metadata.Pairs("authorization", "Bearer user-a"))
		require.NoError(t, err)
		assert.Equal(t, "body-only", resp.(*wrapperspb.StringValue).GetValue())
	})
}
