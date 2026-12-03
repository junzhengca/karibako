package assets

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

type partialImage struct {
	Source string `json:"source"`
	URL    string `json:"url"`
	Digest string `json:"digest"`
	ETag   string `json:"etag"`
	Length int64  `json:"length"`
}

var strongETag = regexp.MustCompile(`^"[^"\x00-\x20\x7f]*"$`)

func urlIdentity(raw string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))
}

// downloadImage runs under the existing per-image lock. Only a fully hashed
// file can be renamed into the final cache path.
func downloadImage(path, rawURL, sum string, limit int64, timeout time.Duration) (string, error) {
	part, metadata := path+".part", path+".part.json"
	source := urlIdentity(rawURL)
	partial, info := readPartial(part, metadata, source, sum, limit)
	var offset int64
	if info != nil {
		offset = info.Size()
		if offset == partial.Length {
			if err := verifyFile(part, sum, limit); err == nil {
				return publishDownload(path, part, metadata)
			}
			info = nil
			offset = 0
		}
	}
	if offset == 0 {
		if err := discardPartial(part, metadata); err != nil {
			return "", err
		}
	}
	client := http.Client{CheckRedirect: func(req *http.Request, previous []*http.Request) error {
		if len(previous) >= 10 {
			return errors.New("too many image download redirects")
		}
		if previous[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
			return errors.New("image download redirects must use HTTPS")
		}
		return nil
	}}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	response, err := requestImage(ctx, &client, rawURL, offset, partial.ETag)
	if err != nil {
		return "", err
	}
	resume := offset > 0 && partial.matches(response, offset)
	if offset > 0 && !resume {
		switch response.StatusCode {
		case http.StatusPartialContent, http.StatusPreconditionFailed, http.StatusRequestedRangeNotSatisfiable:
			response.Body.Close()
			if err := discardPartial(part, metadata); err != nil {
				return "", err
			}
			response, err = requestImage(ctx, &client, rawURL, 0, "")
			if err != nil {
				return "", err
			}
		}
	}
	defer response.Body.Close()
	if !resume && response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download base image from %s: %s", rawURL, response.Status)
	}

	var f *os.File
	if resume {
		f, err = os.OpenFile(part, os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			return "", err
		}
		opened, err := f.Stat()
		if err != nil || !os.SameFile(info, opened) || opened.Size() != offset {
			f.Close()
			return "", errors.New("partial image changed while opening")
		}
	} else {
		if err := discardPartial(part, metadata); err != nil {
			return "", err
		}
		offset = 0
		partial = partialImage{Source: source, URL: urlIdentity(response.Request.URL.String()), Digest: sum,
			ETag: response.Header.Get("ETag"), Length: response.ContentLength}
		if partial.Length > limit {
			return "", fmt.Errorf("%w: exceeds %d bytes", errInvalidImage, limit)
		}
		if !identityEncoding(response) {
			return "", errors.New("download base image: unsupported content encoding")
		}
		f, err = os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return "", err
		}
	}
	keep := false
	defer func() {
		if !keep {
			_ = discardPartial(part, metadata)
		}
	}()
	resumable := partial.Length > 0 && strongETag.MatchString(partial.ETag) && len(partial.ETag) <= 1024
	if !resume && resumable {
		if err := writePartialMetadata(metadata, partial); err != nil {
			f.Close()
			return "", err
		}
	}

	expected := limit
	if partial.Length >= 0 {
		expected = partial.Length
	}
	n, copyErr := io.Copy(f, io.LimitReader(response.Body, expected-offset+1))
	closeErr := f.Close()
	total := n + offset
	if closeErr != nil {
		return "", closeErr
	}
	if total > expected {
		if total > limit {
			return "", fmt.Errorf("%w: exceeds %d bytes", errInvalidImage, limit)
		}
		return "", errors.New("image response exceeded its advertised size")
	}
	if copyErr != nil || (partial.Length >= 0 && total != partial.Length) {
		keep = resumable && total > 0 && total < partial.Length
		if copyErr == nil {
			copyErr = io.ErrUnexpectedEOF
		}
		return "", fmt.Errorf("download base image: %w", copyErr)
	}
	if err := verifyFile(part, sum, limit); err != nil {
		return "", err
	}
	return publishDownload(path, part, metadata)
}

func requestImage(ctx context.Context, client *http.Client, rawURL string, offset int64, tag string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept-Encoding", "identity")
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		req.Header.Set("If-Range", tag)
	}
	response, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download base image: %w", err)
	}
	return response, nil
}

func identityEncoding(response *http.Response) bool {
	encoding := response.Header.Get("Content-Encoding")
	return encoding == "" || strings.EqualFold(encoding, "identity")
}

func (p partialImage) matches(response *http.Response, offset int64) bool {
	rangeHeader := fmt.Sprintf("bytes %d-%d/%d", offset, p.Length-1, p.Length)
	return response.StatusCode == http.StatusPartialContent &&
		response.Header.Get("Content-Range") == rangeHeader &&
		response.Header.Get("ETag") == p.ETag &&
		urlIdentity(response.Request.URL.String()) == p.URL &&
		identityEncoding(response) &&
		(response.ContentLength < 0 || response.ContentLength == p.Length-offset)
}

func readPartial(part, metadata, source, sum string, limit int64) (partialImage, os.FileInfo) {
	var partial partialImage
	metaInfo, err := os.Lstat(metadata)
	if err != nil || !metaInfo.Mode().IsRegular() || metaInfo.Size() > 4096 {
		return partial, nil
	}
	data, err := os.ReadFile(metadata)
	if err != nil || json.Unmarshal(data, &partial) != nil ||
		partial.Source != source || partial.Digest != sum || partial.Length <= 0 || partial.Length > limit ||
		len(partial.ETag) > 1024 || !strongETag.MatchString(partial.ETag) {
		return partialImage{}, nil
	}
	info, err := os.Lstat(part)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > partial.Length {
		return partialImage{}, nil
	}
	return partial, info
}

func writePartialMetadata(path string, partial partialImage) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	err = json.NewEncoder(f).Encode(partial)
	return errors.Join(err, f.Close())
}

func discardPartial(part, metadata string) error {
	for _, file := range []string{metadata, part} {
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func publishDownload(path, part, metadata string) (string, error) {
	if err := os.Rename(part, path); err != nil {
		return "", err
	}
	_ = os.Remove(metadata)
	return path, nil
}
