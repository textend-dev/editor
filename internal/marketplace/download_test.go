package marketplace

import (
	"bytes"
	"crypto/sha512"
	"encoding/base64"
	"fmt"
	"net/http"
	"testing"

	"github.com/textend-dev/editor/internal/extension"
)

// TestDownload 只查询用户点选的版本，并以该版本的 dist 信息下载和核对归档。
func TestDownload(t *testing.T) {
	listing := Listing{Manifest: extension.Manifest{PackageName: "@textend/extension-language-json", Version: "1.4.0"}}
	const archive = "package contents"
	const tarball = "https://registry.npmjs.org/@textend/extension-language-json/-/language-json-1.4.0.tgz"
	digest := sha512.Sum512([]byte(archive))
	metadata := fmt.Sprintf(`{"dist":{"tarball":%q,"integrity":"sha512-%s"}}`, tarball, base64.StdEncoding.EncodeToString(digest[:]))

	for _, test := range []struct {
		name   string
		status int
		data   string
	}{
		{"exact", 200, archive}, {"unavailable", 404, ""}, {"corrupt", 200, archive + "!"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var requests []string
			client := &http.Client{Transport: transport(func(request *http.Request) (*http.Response, error) {
				address := request.URL.String()
				requests = append(requests, address)

				switch address {
				case "https://registry.npmjs.org/@textend%2Fextension-language-json/1.4.0":
					return reply(test.status, metadata)
				case tarball:
					return reply(200, test.data)
				}
				t.Fatal(address)
				return nil, nil
			})}
			var output bytes.Buffer
			err := listing.Download(t.Context(), client, &output)

			if test.name == "exact" {
				if err != nil || output.String() != archive || len(requests) != 2 {
					t.Fatalf("download = %q, %v, %v", output.String(), err, requests)
				}
			} else if err == nil || (test.status == 404 && len(requests) != 1) {
				t.Fatalf("download error = %v, %v", err, requests)
			}
		})
	}
}
