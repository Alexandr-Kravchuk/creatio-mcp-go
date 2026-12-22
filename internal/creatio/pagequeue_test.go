package creatio

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

// pageDeadlines notes how much time each request is given.
type pageDeadlines struct {
	next  http.RoundTripper
	given map[string]time.Duration
}

func (d *pageDeadlines) RoundTrip(r *http.Request) (*http.Response, error) {
	if deadline, ok := r.Context().Deadline(); ok && !strings.HasSuffix(r.URL.Path, "/Login") {
		name := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		if left := time.Until(deadline); d.given[name] == 0 || left < d.given[name] {
			d.given[name] = left
		}
	}
	return d.next.RoundTrip(r)
}

// clio waits for a page request as long as it takes. A lookup cut off early reads as "the design package has no
// such schema", and the save creates a second one.
func TestPageRequestsHaveNoTimeLimitOfTheirOwn(t *testing.T) {
	stand := &pageWriteStand{t: t, replacing: true, checksums: []string{"c"}, ownBody: pageWriteTestPage("[]")}
	server := groupCServer(t, func(path string, body map[string]any) (int, string) {
		if strings.HasSuffix(path, "/GetPackageProperties") {
			return http.StatusOK, `{"success":true,"package":{"name":"Pkg"}}`
		}
		status, answer := stand.handle(path, body)
		return status, strings.Replace(answer, `[{"UId":"own"}]`, `[{"UId":"own","Name":"UsrP","PackageUId":"base","PackageName":"Pkg"}]`, 1)
	})
	defer server.Close()
	client := newFormsTestClient(t, server.URL)
	seen := &pageDeadlines{next: http.DefaultTransport, given: map[string]time.Duration{}}
	client.http.Transport = seen
	ctx := context.Background()
	for name, run := range map[string]func() string{
		"update-page": func() string {
			return client.UpdatePage(ctx, &PageUpdateRequest{SchemaName: "UsrP", Body: pageWriteTestPage("[]"), Force: true}).Error
		},
		"get-page":           func() string { return client.GetPage(ctx, PageGetRequest{SchemaName: "UsrP"}).Error },
		"get-page-hierarchy": func() string { return client.GetPageHierarchy(ctx, PageHierarchyRequest{SchemaName: "UsrP"}).Error },
	} {
		clear(seen.given)
		if problem := run(); problem != "" {
			t.Fatalf("%s: %s", name, problem)
		}
		if name == "update-page" && len(seen.given) != 6 {
			t.Errorf("update-page sent %v", seen.given)
		}
		for request, left := range seen.given {
			if left < time.Hour {
				t.Errorf("%s gives %s only %s", name, request, left.Round(time.Second))
			}
		}
	}
}

func TestInPageQueueRunsOneCallPerConnection(t *testing.T) {
	first, second := newFormsTestClient(t, "http://queue.example"), newFormsTestClient(t, "http://queue.example")
	other := newFormsTestClient(t, "http://other.example")
	err := first.InPageQueue(context.Background(), func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		if err := second.InPageQueue(ctx, func() { t.Error("two calls of one connection ran at once") }); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("waiting call: %v", err)
		}
		if err := other.InPageQueue(context.Background(), func() {}); err != nil {
			t.Errorf("another environment waited: %v", err)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := second.InPageQueue(context.Background(), func() {}); err != nil {
		t.Fatal(err)
	}
}
