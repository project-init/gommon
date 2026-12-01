package githubclient

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	gh "github.com/google/go-github/v74/github"
	gerror "github.com/project-init/gommon/pkg/errors"
)

const (
	testAppID          = 7
	testInstallationID = 42
)

// testKey is a throwaway App key, generated once per test run.
var testKey = sync.OnceValue(func() *rsa.PrivateKey {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return key
})

func testKeyPEM() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(testKey())})
}

// fixture returns one of GitHub's documented examples from testdata, verbatim. Each file is the
// value of components.examples.<name> in github/rest-api-description's api.github.com.json.
func fixture(t *testing.T, name string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// accessToken is GitHub's installation-token example, the response to POST
// /app/installations/{installation_id}/access_tokens, with two values overridden: the token, so a
// test can tell mints apart, and expires_at, which the example sets in 2016, so the token is not
// already expired.
func accessToken(t *testing.T, token string, expiresAt time.Time) string {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal([]byte(fixture(t, "installation-token")), &body); err != nil {
		t.Fatal(err)
	}
	body["token"] = token
	body["expires_at"] = expiresAt.UTC().Format(time.RFC3339)
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// appJWT returns the App ID a request's Authorization: Bearer JWT names, once its signature checks
// out against the test key.
func appJWT(t *testing.T, authorization string) string {
	t.Helper()
	raw, ok := strings.CutPrefix(authorization, "Bearer ")
	if !ok {
		t.Errorf("authorization = %q, want a bearer JWT", authorization)
		return ""
	}
	token, err := jwt.Parse(raw, func(*jwt.Token) (any, error) { return &testKey().PublicKey, nil },
		jwt.WithValidMethods([]string{"RS256"}))
	if err != nil {
		t.Errorf("JWT does not verify: %v", err)
		return ""
	}
	issuer, _ := token.Claims.GetIssuer()
	return issuer
}

// recordSleeps returns a factory for transports that record each retry wait instead of sleeping.
func recordSleeps(timeout time.Duration) (func() *retryTransport, *[]time.Duration) {
	var mu sync.Mutex
	var slept []time.Duration
	return func() *retryTransport {
		return &retryTransport{timeout: timeout, sleep: func(_ context.Context, d time.Duration) error {
			mu.Lock()
			defer mu.Unlock()
			slept = append(slept, d)
			return nil
		}}
	}, &slept
}

func TestInstallationClientAndTokenShareOneToken(t *testing.T) {
	var mints int
	var tokenBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/app/installations/42/access_tokens":
			mints++
			body, _ := io.ReadAll(r.Body)
			tokenBody = string(body)
			if r.Method != http.MethodPost || appJWT(t, r.Header.Get("Authorization")) != "7" {
				t.Errorf("token request = %s, want a POST signed by App 7", r.Method)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, accessToken(t, "ghs_16C7e42F292c6912E7710c838347Ae178B4a", time.Now().Add(time.Hour)))
		case "/api/v3/user":
			if got := r.Header.Get("Authorization"); got != "Bearer ghs_16C7e42F292c6912E7710c838347Ae178B4a" {
				t.Errorf("authorization = %q, want the installation token", got)
			}
			_, _ = io.WriteString(w, fixture(t, "private-user"))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)

	installation, err := NewInstallation(testAppID, testInstallationID, testKeyPEM(), server.URL+"/api/v3", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := installation.Client.Users.Get(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second) // fails, not hangs, if the REST call kept the gate
	defer cancel()
	token, err := installation.Token(ctx)
	if err != nil || token != "ghs_16C7e42F292c6912E7710c838347Ae178B4a" {
		t.Fatalf("Token = %q, %v", token, err)
	}
	if mints != 1 {
		t.Errorf("mints = %d, want the REST call and Token to share one token", mints)
	}
	if strings.TrimSpace(tokenBody) != "{}" {
		t.Errorf("token request body = %q, want no limits without permissions", tokenBody)
	}
}

func TestInstallationRequestsItsPermissions(t *testing.T) {
	var tokenBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		tokenBody = string(body)
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, accessToken(t, "ghs_read", time.Now().Add(time.Hour)))
	}))
	t.Cleanup(server.Close)

	read := gh.Ptr("read")
	installation, err := NewInstallation(testAppID, testInstallationID, testKeyPEM(), server.URL,
		&gh.InstallationPermissions{PullRequests: read, Issues: read, Metadata: read})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := installation.Token(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := `{"permissions":{"issues":"read","metadata":"read","pull_requests":"read"}}`
	if strings.TrimSpace(tokenBody) != want {
		t.Errorf("token request body = %s, want %s", tokenBody, want)
	}
}

func TestInstallationRetryCarriesAFreshToken(t *testing.T) {
	var mints, calls int
	var sent []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/access_tokens") {
			mints++
			// Under a minute left, so every request mints again.
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, accessToken(t, "ghs_"+string(rune('a'+mints-1)), time.Now().Add(30*time.Second)))
			return
		}
		calls++
		sent = append(sent, r.Header.Get("Authorization"))
		if calls == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, fixture(t, "private-user"))
	}))
	t.Cleanup(server.Close)

	transports, _ := recordSleeps(0)
	installation, err := newInstallation(testAppID, testInstallationID, testKeyPEM(), server.URL, nil, transports)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := installation.Client.Users.Get(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 2 || sent[0] != "Bearer ghs_a" || sent[1] != "Bearer ghs_b" {
		t.Errorf("authorizations = %q, want the retry to carry a newly minted token", sent)
	}
}

func TestInstallationRetriesAFailedMint(t *testing.T) {
	var issuers []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		issuers = append(issuers, appJWT(t, r.Header.Get("Authorization")))
		if len(issuers) == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, accessToken(t, "ghs_second", time.Now().Add(time.Hour)))
	}))
	t.Cleanup(server.Close)

	transports, slept := recordSleeps(0)
	installation, err := newInstallation(testAppID, testInstallationID, testKeyPEM(), server.URL, nil, transports)
	if err != nil {
		t.Fatal(err)
	}
	token, err := installation.Token(context.Background())
	if err != nil || token != "ghs_second" {
		t.Fatalf("Token = %q, %v", token, err)
	}
	if len(issuers) != 2 || issuers[1] != "7" || len(*slept) != 1 {
		t.Errorf("JWT issuers = %q, waits = %v; want the 502 retried once with a signed JWT", issuers, *slept)
	}
}

func TestInstallationMintFailsFastOnARateLimit(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(server.Close)

	installation, err := NewInstallation(testAppID, testInstallationID, testKeyPEM(), server.URL, nil, FailOnRateLimit())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second) // ends a wait FailOnRateLimit should skip
	defer cancel()
	if _, err := installation.Token(ctx); !errors.Is(err, ErrRateLimited) || calls != 1 {
		t.Errorf("Token error = %v after %d calls, want ErrRateLimited after one", err, calls)
	}
}

func TestInstallationReportsGitHubsReasonForRefusingAToken(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/access_tokens") {
			_, _ = io.WriteString(w, fixture(t, "private-user"))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		// GitHub documents no body for this 401, only the basic-error schema, so this is the one
		// documented basic-error example.
		_, _ = io.WriteString(w, fixture(t, "code-scanning-bad-request"))
	}))
	t.Cleanup(server.Close)

	installation, err := NewInstallation(testAppID, testInstallationID, testKeyPEM(), server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := installation.Token(context.Background()); err == nil || !strings.Contains(err.Error(), "The alert_number is not valid") {
		t.Errorf("Token error = %v, want GitHub's message", err)
	}
	if _, _, err := installation.Client.Users.Get(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "The alert_number is not valid") {
		t.Errorf("Users.Get error = %v, want GitHub's message", err)
	}
}

func TestInstallationTokenTimeoutIsErrTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body) // the server notices a hang-up only once the body is read
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)

	transports, _ := recordSleeps(30 * time.Millisecond)
	installation, err := newInstallation(testAppID, testInstallationID, testKeyPEM(), server.URL, nil, transports)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second) // outlasts the client's own timeout
	defer cancel()
	if _, err := installation.Token(ctx); !errors.Is(err, gerror.ErrTimeout) {
		t.Errorf("Token error = %v, want ErrTimeout", err)
	}
}

func TestAppClientSendsAJWT(t *testing.T) {
	var issuers []string
	var accepts [][]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		issuers = append(issuers, appJWT(t, r.Header.Get("Authorization")))
		accepts = append(accepts, r.Header.Values("Accept"))
		if len(issuers) == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = io.WriteString(w, fixture(t, "integration"))
	}))
	t.Cleanup(server.Close)

	client, err := newApp(testAppID, testKeyPEM(), server.URL, &retryTransport{sleep: func(context.Context, time.Duration) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	app, _, err := client.Apps.Get(context.Background(), "")
	if err != nil || app.GetSlug() != "octoapp" {
		t.Fatalf("Apps.Get = %v, %v", app, err)
	}
	if len(issuers) != 2 || issuers[0] != "7" || issuers[1] != "7" {
		t.Errorf("JWT issuers = %q, want App 7 on the first attempt and the retry", issuers)
	}
	// ghinstallation adds an Accept value to the request it is given, so a reused request gains one
	// per attempt.
	if len(accepts) != 2 || !reflect.DeepEqual(accepts[0], accepts[1]) {
		t.Errorf("Accept per attempt = %q, want the retry to send what the first attempt sent", accepts)
	}
}

func TestInstallationTokenWaiterHonorsItsContext(t *testing.T) {
	minting := make(chan struct{})
	release := make(chan struct{})
	var mintOnce, releaseOnce sync.Once
	releaseMint := func() { releaseOnce.Do(func() { close(release) }) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mintOnce.Do(func() { close(minting) })
		<-release
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, accessToken(t, "ghs_slow", time.Now().Add(time.Hour)))
	}))
	t.Cleanup(server.Close)

	installation, err := NewInstallation(testAppID, testInstallationID, testKeyPEM(), server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	first := make(chan error, 1)
	go func() {
		_, err := installation.Token(context.Background())
		first <- err
	}()
	<-minting
	// Lets the slow mint finish if the second call blocks on it, so a broken gate fails, not hangs.
	timer := time.AfterFunc(time.Second, releaseMint)
	defer timer.Stop()

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err = installation.Token(ctx)
	elapsed := time.Since(started)
	releaseMint()
	if !errors.Is(err, context.DeadlineExceeded) || elapsed > 500*time.Millisecond {
		t.Errorf("Token = %v after %s, want its own deadline at once while another call mints", err, elapsed)
	}
	if err := <-first; err != nil {
		t.Errorf("slow Token = %v", err)
	}
}
