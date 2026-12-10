package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (rt roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return rt(r) }
func TestVerifiedReleaseStagesOnlyExpectedBinary(t *testing.T) {
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for _, file := range []struct{ name, body string }{{"unrelated/sms2gram-ui", "other"}, {"./opt/bin/sms2gram-ui", "expected"}} {
		tw.WriteHeader(&tar.Header{Name: file.name, Size: int64(len(file.body)), Mode: 0755})
		tw.Write([]byte(file.body))
	}
	tw.Close()
	gw.Close()
	sum := fmt.Sprintf("%x", sha256.Sum256(buf.Bytes()))
	g := Github{Repo: "test/repo", DestBin: filepath.Join(t.TempDir(), "sms2gram-ui.next")}
	g.HTTP = &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		data := buf.Bytes()
		if req.URL.Path == "/repos/test/repo/releases/latest" {
			data, _ = json.Marshal(map[string]any{"tag_name": "v1.2.3", "assets": []apiAsset{{Name: "sms2gram-ui-installer-aarch64.tar.gz"}, {Name: "sms2gram-ui_v1.2.3_aarch64.tar.gz", BrowserDownloadURL: "https://fixture/archive", Digest: "sha256:" + sum}}})
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})}
	a, err := g.ResolveLatest(context.Background(), "https://fixture", "arm64")
	if err != nil {
		t.Fatal(err)
	}
	if err = g.Install(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(g.DestBin)
	if string(b) != "expected" {
		t.Fatal("wrong binary")
	}
	a.SHA256 = fmt.Sprintf("%064x", 0)
	if err = g.Install(context.Background(), a); err == nil {
		t.Fatal("bad digest accepted")
	}
	b, _ = os.ReadFile(g.DestBin)
	if string(b) != "expected" {
		t.Fatal("staged binary damaged")
	}
}
