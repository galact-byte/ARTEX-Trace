package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// This offline staging driver accepts only CI fixture paths. The candidate is
// an unmodified product executable built and packaged by the normal pipeline.
func TestAutomaticUpdateStageProduct(t *testing.T) {
	archive := os.Getenv("ARTEX_UPDATE_PRODUCT_ARCHIVE")
	if archive == "" {
		t.Skip("native product integration fixture only")
	}
	file, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.New()
	size, err := io.Copy(digest, file)
	_ = file.Close()
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(archive)
	base := "https://github.com/" + Repo + "/releases/download/v0.5.4/"
	release := &Release{TagName: "v0.5.4", Assets: []Asset{{Name: name, URL: base + name, Size: size}, {Name: sumsAsset, URL: base + sumsAsset}}}
	client := NewClient("")
	client.Transport = publicReleaseTransport(func(request *http.Request) (*http.Response, error) {
		switch request.URL.String() {
		case base + sumsAsset:
			return publicReleaseResponse(request, http.StatusOK, hex.EncodeToString(digest.Sum(nil))+"  "+name+"\n"), nil
		case base + name:
			body, err := os.Open(archive)
			if err != nil {
				return nil, err
			}
			response := publicReleaseResponse(request, http.StatusOK, "")
			response.Body = body
			return response, nil
		default:
			return nil, fmt.Errorf("unexpected fixture request: %s", request.URL)
		}
	})
	if err := StageDelivery(context.Background(), client, release, "v0.5.3", os.Getenv("ARTEX_UPDATE_PRODUCT_DELIVERY"), nil); err != nil {
		t.Fatal(err)
	}
}
