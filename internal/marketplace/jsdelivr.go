package marketplace

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/textend-dev/editor/internal/extension"
)

func manifestPath(name, version string) string {
	return "npm/" + name + "@" + version + "/package.json"
}

// Related 按清单声明的完整包名批量读取配套扩展的最新发布清单。
func Related(ctx context.Context, client *http.Client, names []string) (map[string]extension.Manifest, error) {
	if len(names) == 0 {
		return nil, nil
	}
	paths := make([]string, len(names))

	for index, name := range names {
		paths[index] = manifestPath(name, "latest")
	}
	manifests, err := fetchManifests(ctx, client, paths)

	for name := range manifests {
		if !slices.Contains(names, name) {
			delete(manifests, name)
		}
	}
	return manifests, err
}

func fetchManifests(ctx context.Context, client *http.Client, paths []string) (map[string]extension.Manifest, error) {
	body, err := get(ctx, client, "https://cdn.jsdelivr.net/combine/"+strings.Join(paths, ","))

	if err != nil {
		return nil, fmt.Errorf("fetch manifests from jsDelivr: %w", err)
	}
	defer body.Close()
	decoder := jsontext.NewDecoder(body, jsontext.AllowDuplicateNames(true))
	manifests := make(map[string]extension.Manifest, len(paths))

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
			manifests[manifest.PackageName] = manifest
		}
	}
	return manifests, nil
}

// listings 一次读取整页清单，以完整包名和版本匹配，按 npm 顺序返回有效扩展。
func listings(ctx context.Context, client *http.Client, results []registryResult) ([]Listing, error) {
	paths := make([]string, len(results))

	for index, result := range results {
		paths[index] = manifestPath(result.Package.Name, result.Package.Version)
	}
	manifests, err := fetchManifests(ctx, client, paths)

	if err != nil {
		return nil, err
	}
	items := make([]Listing, 0, len(results))

	for _, result := range results {
		pkg := result.Package
		manifest, ok := manifests[pkg.Name]

		if !ok || manifest.Version != pkg.Version {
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
