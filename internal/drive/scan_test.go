package drive

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/sylphiras/phoenix-panel/internal/malware"
	"github.com/sylphiras/phoenix-panel/internal/settings"
)

type evilEngine struct{}

func (evilEngine) Name() string { return "Test" }
func (evilEngine) Scan(_ context.Context, f *malware.File) (malware.Verdict, error) {
	b, err := os.ReadFile(f.Path)
	if err != nil {
		return malware.Verdict{}, err
	}
	if bytes.Contains(b, []byte("EVIL")) {
		return malware.Verdict{Infected: true, Signature: "Evil.Test"}, nil
	}
	return malware.Verdict{}, nil
}

func TestDrivePutIsScanned(t *testing.T) {
	svc := &Service{Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Malware: &malware.Scanner{
		Settings: settings.NewStatic(map[string]string{malware.KeyEnabled: "true"}),
		Engines:  func(context.Context) []malware.Engine { return []malware.Engine{evilEngine{}} },
	}}
	svc.init()
	rg := &rig{fs: newMemFS()}
	rg.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		svc.dav.Serve(w, r, prefix, &Session{
			FS:  rg.fs,
			Can: func(string) bool { return true },
			Log: func(e string, props ...Prop) { rg.logs = append(rg.logs, logged{e, props}) },
		})
	}))
	defer rg.srv.Close()

	resp, body := rg.do(t, http.MethodPut, "/ok.txt", "hello")
	want(t, resp, http.StatusCreated, body)
	resp, body = rg.do(t, http.MethodGet, "/ok.txt", "")
	if body != "hello" {
		t.Fatalf("clean file = %q", body)
	}

	resp, body = rg.do(t, http.MethodPut, "/bad.jar", "xxEVILxx")
	want(t, resp, http.StatusForbidden, body)
	if !strings.Contains(body, "Evil.Test") {
		t.Fatalf("body = %q", body)
	}
	if resp, _ := rg.do(t, http.MethodGet, "/bad.jar", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("an infected file must not be written, got %d", resp.StatusCode)
	}
	if len(rg.logs) == 0 || rg.logs[len(rg.logs)-1].event != "server:file.upload-blocked" {
		t.Fatalf("logs = %+v", rg.logs)
	}
}
