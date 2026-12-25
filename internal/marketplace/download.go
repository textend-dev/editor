package marketplace

import (
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

// Download 按用户点选的确切版本读取 npm 发布记录，边写入归档边计算校验值。
func (listing Listing) Download(ctx context.Context, client *http.Client, archive io.Writer) error {
	address := "https://registry.npmjs.org/" + url.PathEscape(listing.PackageName) + "/" + url.PathEscape(listing.Version)
	body, err := get(ctx, client, address)

	if err != nil {
		return fmt.Errorf("fetch %s@%s: %w", listing.PackageName, listing.Version, err)
	}
	var release struct {
		Dist struct {
			Tarball   string `json:"tarball"`
			Integrity string `json:"integrity"`
		} `json:"dist"`
	}
	err = json.UnmarshalRead(body, &release)
	body.Close()

	if err != nil {
		return fmt.Errorf("decode npm release: %w", err)
	}
	stream, err := get(ctx, client, release.Dist.Tarball)

	if err != nil {
		return fmt.Errorf("download %s@%s: %w", listing.PackageName, listing.Version, err)
	}
	defer stream.Close()
	hash := sha512.New()

	if _, err := io.Copy(io.MultiWriter(archive, hash), stream); err != nil {
		return fmt.Errorf("read %s@%s: %w", listing.PackageName, listing.Version, err)
	}
	if "sha512-"+base64.StdEncoding.EncodeToString(hash.Sum(nil)) != release.Dist.Integrity {
		return fmt.Errorf("npm integrity check failed for %s@%s", listing.PackageName, listing.Version)
	}
	return nil
}
