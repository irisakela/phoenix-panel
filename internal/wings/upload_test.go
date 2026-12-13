package wings

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/sylphiras/phoenix-panel/internal/models"
)

func TestUploadFiles(t *testing.T) {
	got := map[string]string{}
	var query string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/upload/file" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		query = r.URL.RawQuery
		mr, err := r.MultipartReader()
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		for {
			p, err := mr.NextPart()
			if err != nil {
				break
			}
			b, _ := io.ReadAll(p)
			if p.FormName() == "files" {
				got[p.FileName()] = string(b)
			}
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	host, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	p, _ := strconv.Atoi(port)
	node := &models.Node{Scheme: "http", FQDN: host, DaemonListen: uint16(p)}

	dir := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	files := []UploadFile{{Name: "a.txt", Path: write("x", "alpha")}, {Name: "b.jar", Path: write("y", "beta")}}
	c := &Client{}
	if err := c.UploadFiles(context.Background(), node, "tok", "/plugins", files); err != nil {
		t.Fatal(err)
	}
	if got["a.txt"] != "alpha" || got["b.jar"] != "beta" || len(got) != 2 {
		t.Fatalf("got %v", got)
	}
	if query != "directory=%2Fplugins&token=tok" {
		t.Fatalf("query %q", query)
	}

	// Wings errors come back as DaemonConnectionException.
	node.FQDN = "127.0.0.1"
	node.DaemonListen = 1
	if err := c.UploadFiles(context.Background(), node, "tok", "/", files); err == nil {
		t.Fatal("an unreachable node must fail")
	}
}
