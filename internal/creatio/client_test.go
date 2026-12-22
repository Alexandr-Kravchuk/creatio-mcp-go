package creatio

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestListAppsFormsUsesRootLoginCSRFAndLegacyServiceRoute(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ServiceModel/AuthService.svc/Login":
			if r.Method != http.MethodPost {
				t.Fatalf("login method = %s", r.Method)
			}
			http.SetCookie(w, &http.Cookie{Name: "BPMCSRF", Value: "csrf-token", Path: "/"})
			_, _ = io.WriteString(w, `{"Code":0}`)
		case "/0/DataService/json/SyncReply/SelectQuery":
			if got := r.Header.Get("BPMCSRF"); got != "csrf-token" {
				t.Fatalf("BPMCSRF = %q", got)
			}
			if got := r.Header.Get("Authorization"); got != "" {
				t.Fatalf("unexpected Authorization = %q", got)
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(body), `"rootSchemaName":"SysInstalledApp"`) {
				t.Fatalf("wrong query: %s", body)
			}
			_, _ = io.WriteString(w, `{"success":true,"rows":[{"Id":"id-1","Name":"Sales","Code":"Sales","Version":"","Description":"app"}]}`)
		default:
			t.Fatalf("unexpected route %s", r.URL.Path)
		}
	}))
	defer server.Close()

	client, err := NewClient(Config{BaseURL: server.URL, Login: "example-user", Password: "replace-me"})
	if err != nil {
		t.Fatal(err)
	}
	apps, err := client.ListApps(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 1 || apps[0] != (App{ID: "id-1", Name: "Sales", Code: "Sales", Version: "none", Description: "app"}) {
		t.Fatalf("apps = %#v", apps)
	}
}

func TestListAppsOAuthUsesBearerAndNetCoreRoute(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/connect/token":
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			if got := r.Form.Get("grant_type"); got != "client_credentials" {
				t.Fatalf("grant_type = %q", got)
			}
			user, secret, ok := r.BasicAuth()
			if !ok || user != "id" || secret != "secret" {
				t.Fatalf("basic auth = %q %q %t", user, secret, ok)
			}
			_, _ = io.WriteString(w, `{"access_token":"token"}`)
		case "/DataService/json/SyncReply/SelectQuery":
			if got := r.Header.Get("Authorization"); got != "Bearer token" {
				t.Fatalf("Authorization = %q", got)
			}
			_, _ = io.WriteString(w, `{"success":true,"rows":[]}`)
		default:
			t.Fatalf("unexpected route %s", r.URL.Path)
		}
	}))
	defer server.Close()

	client, err := NewClient(Config{BaseURL: server.URL, ClientID: "id", Secret: "secret", TokenURL: server.URL + "/connect/token", IsNetCore: true})
	if err != nil {
		t.Fatal(err)
	}
	if apps, err := client.ListApps(context.Background()); err != nil || len(apps) != 0 {
		t.Fatalf("apps = %#v, err = %v", apps, err)
	}
}

func TestODataReadUsesLegacyRouteCSRFAndBoundedQuery(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ServiceModel/AuthService.svc/Login":
			http.SetCookie(w, &http.Cookie{Name: "BPMCSRF", Value: "csrf-token", Path: "/"})
			_, _ = io.WriteString(w, `{"Code":0}`)
		case "/0/odata/Contact":
			if got := r.Header.Get("BPMCSRF"); got != "csrf-token" {
				t.Fatalf("BPMCSRF = %q", got)
			}
			query := r.URL.Query()
			if got := query.Get("$select"); got != "Id,Name" {
				t.Fatalf("$select = %q", got)
			}
			if got := query.Get("$orderby"); got != "Name desc" {
				t.Fatalf("$orderby = %q", got)
			}
			if got := query.Get("$top"); got != "1" {
				t.Fatalf("$top = %q", got)
			}
			_, _ = io.WriteString(w, `{"@odata.context":"x/$metadata#Contact(Id,Name)","@odata.count":1,"value":[{"Id":"id-1","Name":"Ada"}]}`)
		default:
			t.Fatalf("unexpected route %s", r.URL.Path)
		}
	}))
	defer server.Close()

	client, err := NewClient(Config{BaseURL: server.URL, Login: "example-user", Password: "replace-me"})
	if err != nil {
		t.Fatal(err)
	}
	top := 1
	result := client.ODataRead142(context.Background(), ODataReadArgs{
		Entity: "Contact", OrderBy: "Name desc", Top: &top, Count: true,
	}, []string{"Id", "Name"}, nil)
	if !result.Success || *result.Count != 1 || *result.TotalCount != 1 || string(result.Value) != `[{"Id":"id-1","Name":"Ada"}]` {
		t.Fatalf("result = %#v", result)
	}
}

func TestODataReadRejectsUnsafeQueryBeforeAuthenticating(t *testing.T) {
	// The entity is refused by the local checks, before any client or request exists.
	if failure, _, _ := ODataReadPrepare(ODataReadArgs{Entity: "Contact?$top=10000"}, false); failure == nil || *failure.ErrorCode != "argument" {
		t.Fatal("unsafe entity was accepted")
	}
}

func TestODataReadOAuthUsesBearerAndNetCoreRoute(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/connect/token":
			_, _ = io.WriteString(w, `{"access_token":"token"}`)
		case "/odata/Account":
			if got := r.Header.Get("Authorization"); got != "Bearer token" {
				t.Fatalf("Authorization = %q", got)
			}
			_, _ = io.WriteString(w, `{"@odata.context":"x/$metadata#Account","value":[]}`)
		default:
			t.Fatalf("unexpected route %s", r.URL.Path)
		}
	}))
	defer server.Close()

	client, err := NewClient(Config{
		BaseURL: server.URL, ClientID: "id", Secret: "secret", TokenURL: server.URL + "/connect/token", IsNetCore: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result := client.ODataRead142(context.Background(), ODataReadArgs{Entity: "Account"}, nil, nil); !result.Success || string(result.Value) != "[]" {
		t.Fatalf("result = %#v", result)
	}
}

func TestListAppsResponseMatchesClioMCPEnvelope(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ServiceModel/AuthService.svc/Login":
			http.SetCookie(w, &http.Cookie{Name: "BPMCSRF", Value: "csrf-token", Path: "/"})
			_, _ = io.WriteString(w, `{"Code":0}`)
		case "/0/DataService/json/SyncReply/SelectQuery":
			_, _ = io.WriteString(w, `{"success":true,"rows":[`+
				`{"Id":"id-3","Name":"sales","Code":"B","Version":"1.0.0","Description":"dropped"},`+
				`{"Id":"id-2","Name":"Sales","Code":"a","Version":""},`+
				`{"Id":"id-1","Name":"Case","Code":"Case","Version":"2.0.0"}]}`)
		default:
			t.Fatalf("unexpected route %s", r.URL.Path)
		}
	}))
	defer server.Close()

	client, err := NewClient(Config{BaseURL: server.URL, Login: "example-user", Password: "replace-me"})
	if err != nil {
		t.Fatal(err)
	}
	response := client.ListAppsResponse(context.Background())
	want := []AppListItem{
		{ID: "id-1", Name: "Case", Code: "Case", Version: "2.0.0"},
		{ID: "id-2", Name: "Sales", Code: "a", Version: ""},
		{ID: "id-3", Name: "sales", Code: "B", Version: "1.0.0"},
	}
	if !response.Success || response.Error != "" || len(response.Applications) != len(want) {
		t.Fatalf("response = %#v", response)
	}
	for i := range want {
		if response.Applications[i] != want[i] {
			t.Fatalf("applications[%d] = %#v, want %#v", i, response.Applications[i], want[i])
		}
	}
}

func TestListAppsResponseReportsFailureInsideEnvelope(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ServiceModel/AuthService.svc/Login":
			http.SetCookie(w, &http.Cookie{Name: "BPMCSRF", Value: "csrf-token", Path: "/"})
			_, _ = io.WriteString(w, `{"Code":0}`)
		case "/0/DataService/json/SyncReply/SelectQuery":
			_, _ = io.WriteString(w, `{"success":false,"errorInfo":{"message":"denied"}}`)
		default:
			t.Fatalf("unexpected route %s", r.URL.Path)
		}
	}))
	defer server.Close()

	client, err := NewClient(Config{BaseURL: server.URL, Login: "example-user", Password: "replace-me"})
	if err != nil {
		t.Fatal(err)
	}
	response := client.ListAppsResponse(context.Background())
	if response.Success || response.Applications != nil || !strings.Contains(response.Error, "denied") {
		t.Fatalf("response = %#v", response)
	}
}

func TestClioGateNotFoundAsksToInstallClioGate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ServiceModel/AuthService.svc/Login":
			http.SetCookie(w, &http.Cookie{Name: "BPMCSRF", Value: "csrf-token", Path: "/"})
			_, _ = io.WriteString(w, `{"Code":0}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := NewClient(Config{BaseURL: server.URL, Login: "example-user", Password: "replace-me"})
	if err != nil {
		t.Fatal(err)
	}
	result := client.ListPackageFiles(context.Background(), "Custom")
	if result.Success || !strings.Contains(result.Error, "cliogate") || !strings.Contains(result.Error, minClioGateVersion) {
		t.Fatalf("result = %#v", result)
	}
}

func TestListAppsResponseSerializesLikeClio(t *testing.T) {
	cases := map[string]struct {
		response AppListResponse
		want     string
	}{
		"empty success keeps the list": {AppListResponse{Success: true, Applications: []AppListItem{}}, `{"success":true,"applications":[]}`},
		"failure omits the list":       {AppListResponse{Error: "denied"}, `{"success":false,"error":"denied"}`},
	}
	for name, tc := range cases {
		encoded, err := json.Marshal(tc.response)
		if err != nil || string(encoded) != tc.want {
			t.Fatalf("%s: %s, %v; want %s", name, encoded, err, tc.want)
		}
	}
}

func TestCompareOrdinalIgnoreCaseMatchesDotNet(t *testing.T) {
	// .NET: string.Compare("Customer 360", "Custom_x", StringComparison.OrdinalIgnoreCase) < 0.
	if compareOrdinalIgnoreCase("Customer 360", "Custom_x") >= 0 {
		t.Fatal("letters must sort before '_' as in OrdinalIgnoreCase")
	}
	if compareOrdinalIgnoreCase("sales", "SALES") != 0 {
		t.Fatal("case must be ignored")
	}
}

// Creatio.Client answers with a header named after the cookie and prefers CRT_CSRF; newer Creatio sets only that one.
func TestFormsSessionSendsTheCSRFTokenUnderItsCookiesName(t *testing.T) {
	for _, c := range []struct {
		cookies     map[string]string
		crt, legacy string
	}{
		{map[string]string{"CRT_CSRF": "new"}, "new", ""},
		{map[string]string{"CRT_CSRF": "new", "BPMCSRF": "old"}, "new", ""},
		{map[string]string{"BPMCSRF": "old"}, "", "old"},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/Login") {
				for name, value := range c.cookies {
					http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/"})
				}
				_, _ = io.WriteString(w, `{"Code":0}`)
				return
			}
			if crt, legacy := r.Header.Get("CRT_CSRF"), r.Header.Get("BPMCSRF"); crt != c.crt || legacy != c.legacy {
				t.Errorf("cookies %v: CRT_CSRF %q, BPMCSRF %q", c.cookies, crt, legacy)
			}
			_, _ = io.WriteString(w, `{"success":true,"rows":[]}`)
		}))
		client, err := NewClient(Config{BaseURL: server.URL, Login: "example-user", Password: "replace-me"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.ListApps(context.Background()); err != nil {
			t.Error(err)
		}
		server.Close()
	}
}
