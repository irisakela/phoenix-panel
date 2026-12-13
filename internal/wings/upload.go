package wings

import (
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/sylphiras/phoenix-panel/internal/models"
)

// UploadFile is one file for UploadFiles, read from Path.
type UploadFile struct {
	Name string
	Path string
}

// UploadFiles posts files to Wings' /upload/file endpoint, the way the
// browser does with a signed upload URL. token is a "file-upload" JWT.
// Phoenix uses it to forward uploads it has scanned for malware.
func (c *Client) UploadFiles(ctx context.Context, n *models.Node, token, directory string, files []UploadFile) error {
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		pw.CloseWithError(writeUploadForm(mw, files))
	}()
	q := url.Values{"token": {token}, "directory": {directory}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, BaseURL(n)+"/upload/file?"+q.Encode(), pr)
	if err != nil {
		pr.Close()
		return err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Pterodactyl Panel/v1.0 (Phoenix)")
	resp, err := c.httpClient(30 * time.Minute).Do(req)
	if err != nil {
		pr.Close()
		return connectionError(nil, nil)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return connectionError(resp, body)
	}
	return nil
}

func writeUploadForm(mw *multipart.Writer, files []UploadFile) error {
	for _, f := range files {
		part, err := mw.CreateFormFile("files", f.Name)
		if err != nil {
			return err
		}
		src, err := os.Open(f.Path)
		if err != nil {
			return err
		}
		_, err = io.Copy(part, src)
		src.Close()
		if err != nil {
			return err
		}
	}
	return mw.Close()
}
