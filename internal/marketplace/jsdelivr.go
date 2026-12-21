package marketplace

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/textend-dev/editor/internal/extension"
)

// manifestPath 用 npm 列出的确切版本定位清单。
func manifestPath(name, version string) string {
	return "npm/" + name + "@" + version + "/package.json"
}

// listings 一次读取整页清单，以完整包名和版本匹配，按 npm 顺序返回有效扩展。
func listings(ctx context.Context, client *http.Client, results []registryResult) ([]Listing, error) {
	paths := make([]string, len(results))

	for index, result := range results {
		paths[index] = manifestPath(result.Package.Name, result.Package.Version)
	}
	body, err := get(ctx, client, "https://cdn.jsdelivr.net/combine/"+strings.Join(paths, ","))

	if err != nil {
		return nil, fmt.Errorf("fetch manifests from jsDelivr: %w", err)
	}
	defer body.Close()
	decoder := jsontext.NewDecoder(body)
	manifests := make(map[string]extension.Manifest, len(results))

	// Combine 返回连续的 JSON 值。带关键词的 npm 包未必有有效的扩展清单。
	for {
		data, err := decoder.ReadValue()

		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("decode jsDelivr manifests: %w", err)
		}
		manifest, err := extension.ParseManifest(data, extension.Release)

		if err == nil {
			manifests[manifestPath(manifest.PackageName, manifest.Version)] = manifest
		}
	}
	items := make([]Listing, 0, len(results))

	for index, result := range results {
		pkg := result.Package
		manifest, ok := manifests[paths[index]]

		if !ok {
			continue
		}
		item := Listing{
			Manifest:    manifest,
			PublishedAt: pkg.Date,
			Downloads:   result.Downloads,
			Dependents:  int64(result.Dependents),
		}

		if len(pkg.Maintainers) != 0 {
			item.Maintainer = pkg.Maintainers[0]
		}
		items = append(items, item)
	}
	return items, nil
}
