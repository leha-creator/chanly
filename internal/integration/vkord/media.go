package vkord

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"

	"github.com/leha-creator/chanly/internal/platform/outbound"
)

type MediaInfo struct {
	SHA256 string `json:"sha256"`
}

func (c *Client) GetMediaInfo(ctx context.Context, id string) (MediaInfo, error) {
	var info MediaInfo
	err := c.object(ctx, http.MethodGet, "media", "/v1/media/", id, "/info", nil, &info)
	return info, err
}

// UploadMedia streams a file with a known size. VK treats the object as immutable.
// The caller must reconcile an ambiguous result before retrying the upload.
func (c *Client) UploadMedia(ctx context.Context, id, filename string, file io.Reader, size int64) error {
	if !validID(id) || filename == "" || strings.ContainsAny(filename, "\r\n") || file == nil || size <= 0 || size > 2_000_000_000 {
		return errors.New("invalid VK ORD media upload")
	}
	var envelope bytes.Buffer
	writer := multipart.NewWriter(&envelope)
	if _, err := writer.CreateFormFile("media_file", filename); err != nil {
		return err
	}
	prefixSize := envelope.Len()
	if err := writer.Close(); err != nil {
		return err
	}
	prefix, suffix := envelope.Bytes()[:prefixSize], envelope.Bytes()[prefixSize:]
	body := io.MultiReader(bytes.NewReader(prefix), io.LimitReader(file, size), bytes.NewReader(suffix))
	_, err := c.out.Do(ctx, outbound.Call{
		Operation:   "VKORD.media",
		Method:      http.MethodPut,
		URL:         c.baseURL + "/v1/media/" + url.PathEscape(id),
		Header:      http.Header{"Authorization": {"Bearer " + c.token}},
		BodyReader:  body,
		BodySize:    int64(envelope.Len()) + size,
		ContentType: writer.FormDataContentType(),
		Sensitive:   true,
		NoRetry:     true,
		Upload:      true,
		ObjectType:  "media",
		ObjectID:    id,
	})
	return err
}
