package creatio

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/panics"
)

// panickingTransport is a client with a bug in the requests whose path ends with route: it panics on them while
// armed, before they are sent.
type panickingTransport struct {
	route string
	armed atomic.Bool
}

func (p *panickingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if p.armed.Load() && strings.HasSuffix(r.URL.Path, p.route) {
		panic("broken " + p.route)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func breakRequests(client *Client, route string) *panickingTransport {
	broken := &panickingTransport{route: route}
	broken.armed.Store(true)
	client.http.Transport = broken
	return broken
}

// A login that ends with a panic must release the calls waiting for it, and the next call logs in again.
func TestAPanicDuringTheLoginDoesNotBlockLaterCalls(t *testing.T) {
	server := groupCServer(t, func(string, map[string]any) (int, string) { return http.StatusOK, `{"success":true,"rows":[]}` })
	defer server.Close()
	client := newFormsTestClient(t, server.URL)
	broken := breakRequests(client, "/Login")
	if crash := panics.Try(func() { _, _ = client.ListApps(context.Background()) }); crash == nil {
		t.Fatal("the login did not panic")
	}
	broken.armed.Store(false)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := client.ListApps(ctx); err != nil {
		t.Fatalf("the next call: %v", err)
	}

	// A call that waits for this login reads flight.err once flight.done is closed.
	flight := &authFlight{done: make(chan struct{})}
	client.authFlight = flight
	broken.armed.Store(true)
	if crash := panics.Try(func() { _, _ = client.runLogin(ctx, flight) }); crash == nil {
		t.Fatal("the login did not panic")
	}
	select {
	case <-flight.done:
	default:
		t.Fatal("the waiting calls were not released")
	}
	if flight.err != errLoginCrashed || client.authFlight != nil {
		t.Fatalf("flight = %v, still in the air: %t", flight.err, client.authFlight != nil)
	}
}

// The outcome of a full compile rests on two watchers; a compile must not wait for one that is gone.
func TestPkgWriteCompileEndsWhenAWatcherPanics(t *testing.T) {
	pkgWriteFastCompile(t)
	pkgWriteCompileTimings.fullTimeout, pkgWriteCompileTimings.startupGrace = time.Minute, time.Minute
	pkgWriteCompileTimings.packageBudget, pkgWriteCompileTimings.packageQuietFallback = time.Minute, time.Minute
	silent := func(w http.ResponseWriter, r *http.Request, _ string) {
		select {
		case <-r.Context().Done():
		case <-time.After(30 * time.Second):
		}
	}
	for _, c := range []struct{ name, packageName, route, want string }{
		{"history of a full compile", "", "/SelectQuery", "Error:Following the compilation ended with an internal error: broken /SelectQuery. The build may still be running"},
		{"reload of a full compile", "", "/GetLastCompilationResult", "Error:Following the compilation ended with an internal error: broken /GetLastCompilationResult. The build may still be running"},
		{"history of a package", "UsrPkg", "/SelectQuery", "Error:Package compilation could not be monitored: internal error: broken /SelectQuery"},
	} {
		t.Run(c.name, func(t *testing.T) {
			server := &pkgWriteCompileServer{}
			client := server.start(t)
			broken := breakRequests(client, c.route)
			broken.armed.Store(false)
			server.build = func(w http.ResponseWriter, r *http.Request, body string) {
				broken.armed.Store(true) // the baseline was read before the build request
				silent(w, r, body)
			}
			started := time.Now()
			result := client.Compile(context.Background(), CompileRequest{EnvironmentName: "parity", PackageName: c.packageName})
			values := pkgWriteValues(result)
			if last := values[len(values)-1]; result.ExitCode != 1 || !strings.HasPrefix(last, c.want) {
				t.Fatalf("compile = %q", values)
			}
			if took := time.Since(started); took > 10*time.Second {
				t.Fatalf("the compile waited %s for a watcher that was gone", took)
			}
		})
	}
}

func TestPkgWriteBuildRequestThatPanicsIsAFailedRequest(t *testing.T) {
	pkgWriteFastCompile(t)
	server := &pkgWriteCompileServer{}
	client := server.start(t)
	breakRequests(client, "/Rebuild")
	result := client.Compile(context.Background(), CompileRequest{EnvironmentName: "parity"})
	if values := strings.Join(pkgWriteValues(result), "|"); result.ExitCode != 1 || !strings.Contains(values, "Error:Request error: internal error: broken /Rebuild") {
		t.Fatalf("compile = %q", values)
	}
}

// The version of a process is an addition to the answer about its launch or save.
func TestAPanicInAVersionReadLeavesTheFactsOpen(t *testing.T) {
	client := newFormsTestClient(t, "http://127.0.0.1:1")
	facts := client.processWriteFactsWithin(context.Background(), 10*time.Second, func(context.Context) processDescribeFacts { panic("broken read") })
	if facts.Warning != "the process library read ended with an internal error: broken read, so the version facts were not established" {
		t.Fatalf("facts = %+v", facts)
	}
}
