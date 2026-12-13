package client

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	_ "github.com/go-sql-driver/mysql"
	"github.com/jmoiron/sqlx"

	"github.com/sylphiras/phoenix-panel/internal/activity"
	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/auth"
	"github.com/sylphiras/phoenix-panel/internal/config"
	"github.com/sylphiras/phoenix-panel/internal/crypto/laravel"
	"github.com/sylphiras/phoenix-panel/internal/malware"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/settings"
	"github.com/sylphiras/phoenix-panel/internal/wings"
)

// sigEngine flags files containing "EVIL".
type sigEngine struct{}

func (sigEngine) Name() string { return "Test" }
func (sigEngine) Scan(_ context.Context, f *malware.File) (malware.Verdict, error) {
	r, err := f.Open()
	if err != nil {
		return malware.Verdict{}, err
	}
	defer r.Close()
	b, _ := io.ReadAll(r)
	if bytes.Contains(b, []byte("EVIL")) {
		return malware.Verdict{Infected: true, Signature: "Evil.Test"}, nil
	}
	return malware.Verdict{}, nil
}

type scanFixture struct {
	h        *Handler
	node     *models.Node
	server   *models.Server
	user     *models.User
	received map[string]string
	uploads  int
}

func newScanFixture(t *testing.T, enabled bool) *scanFixture {
	t.Helper()
	f := &scanFixture{received: map[string]string{}}
	wingsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/upload/file" || r.URL.Query().Get("token") == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		f.uploads++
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
			f.received[r.URL.Query().Get("directory")+"/"+p.FileName()] = string(b)
		}
	}))
	t.Cleanup(wingsSrv.Close)

	enc, err := laravel.New("base64:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	token, _ := enc.EncryptString("daemon-token")
	host, port, _ := net.SplitHostPort(wingsSrv.Listener.Addr().String())
	p, _ := strconv.Atoi(port)
	f.node = &models.Node{ID: 1, Scheme: "http", FQDN: host, DaemonListen: uint16(p), DaemonToken: token, UploadSize: 1}
	f.user = &models.User{ID: 5, UUID: "user-uuid"}
	f.server = &models.Server{ID: 9, UUID: "server-uuid", OwnerID: 5}

	values := map[string]string{malware.KeyEnabled: strconv.FormatBool(enabled)}
	db, _ := sqlx.Open("mysql", "nobody:nothing@tcp(127.0.0.1:1)/none?timeout=100ms")
	f.h = &Handler{
		Enc: enc, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Cfg: &config.Config{AppURL: "https://panel.test"},
		Wings: &wings.Client{Enc: enc}, Activity: &activity.Logger{DB: db},
		Malware: &malware.Scanner{Settings: settings.NewStatic(values), Engines: func(context.Context) []malware.Engine {
			return []malware.Engine{sigEngine{}}
		}},
	}
	return f
}

func (f *scanFixture) do(t *testing.T, method, target string, body io.Reader, contentType string, handler api.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, target, body)
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	ctx := auth.WithPrincipal(r.Context(), &auth.Principal{User: f.user})
	ctx = context.WithValue(ctx, serverCtxKey{}, &serverCtx{Server: f.server, Node: f.node})
	w := httptest.NewRecorder()
	api.Wrap(f.h.Log, handler)(w, r.WithContext(ctx))
	return w
}

func form(t *testing.T, files map[string]string) (io.Reader, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for name, body := range files {
		p, _ := mw.CreateFormFile("files", name)
		io.WriteString(p, body)
	}
	mw.Close()
	return &buf, mw.FormDataContentType()
}

func TestUploadURLWithScanning(t *testing.T) {
	f := newScanFixture(t, true)
	w := f.do(t, http.MethodGet, "/files/upload", nil, "", f.h.uploadURL)
	var out struct {
		Attributes struct {
			URL  string `json:"url"`
			Scan bool   `json:"scan"`
		} `json:"attributes"`
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	if !out.Attributes.Scan || strings.Contains(out.Attributes.URL, "token=") {
		t.Fatalf("scanning must not hand out a Wings URL: %s", w.Body)
	}

	f = newScanFixture(t, false)
	w = f.do(t, http.MethodGet, "/files/upload", nil, "", f.h.uploadURL)
	if !strings.Contains(w.Body.String(), "/upload/file?token=") {
		t.Fatalf("without scanning the Wings URL is used: %s", w.Body)
	}
}

func TestScannedUpload(t *testing.T) {
	f := newScanFixture(t, true)
	body, ct := form(t, map[string]string{"a.txt": "hello", "b.jar": "fine"})
	w := f.do(t, http.MethodPost, "/files/upload?directory=/plugins", body, ct, f.h.scannedUpload)
	if w.Code != http.StatusNoContent {
		t.Fatalf("clean upload: %d %s", w.Code, w.Body)
	}
	if f.received["/plugins/a.txt"] != "hello" || f.received["/plugins/b.jar"] != "fine" {
		t.Fatalf("forwarded %v", f.received)
	}

	f = newScanFixture(t, true)
	body, ct = form(t, map[string]string{"ok.txt": "hello", "bad.jar": "xxEVILxx"})
	w = f.do(t, http.MethodPost, "/files/upload", body, ct, f.h.scannedUpload)
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "bad.jar (Test: Evil.Test)") {
		t.Fatalf("infected upload: %d %s", w.Code, w.Body)
	}
	if f.uploads != 0 {
		t.Fatal("nothing may reach Wings when a file is infected")
	}

	// Larger than the node's 1 MB upload limit.
	body, ct = form(t, map[string]string{"big.bin": strings.Repeat("a", 1<<20+1)})
	w = f.do(t, http.MethodPost, "/files/upload", body, ct, f.h.scannedUpload)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("too large: %d %s", w.Code, w.Body)
	}

	f = newScanFixture(t, false)
	body, ct = form(t, map[string]string{"a.txt": "hello"})
	if w := f.do(t, http.MethodPost, "/files/upload", body, ct, f.h.scannedUpload); w.Code != http.StatusBadRequest {
		t.Fatalf("disabled: %d", w.Code)
	}
}

func TestScanWrite(t *testing.T) {
	f := newScanFixture(t, true)
	w := f.do(t, http.MethodPost, "/files/write?file=/a.sh", strings.NewReader("echo EVIL"), "text/plain", f.h.writeFile)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("editor save: %d %s", w.Code, w.Body)
	}
}
