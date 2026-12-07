package web_test

import (
	"go/build"
	"path/filepath"
	"strings"
	"testing"
)

const modulePath = "github.com/sgaunet/gpx-stats"

// TestWebNeverReachesTheDEMClient pins the promise in the README's Privacy
// section: the server makes no outbound connections. internal/dem is the only
// package that dials out, so it must not appear anywhere in internal/web's
// import graph, directly or through a domain package.
//
// The walk uses go/build on source directories, so it needs neither the go
// command nor the network.
func TestWebNeverReachesTheDEMClient(t *testing.T) {
	const forbidden = modulePath + "/internal/dem"
	root := filepath.Join("..", "..")

	seen := map[string]bool{}
	var walk func(pkg string, chain []string)
	walk = func(pkg string, chain []string) {
		if seen[pkg] {
			return
		}
		seen[pkg] = true
		chain = append(chain, pkg)
		if pkg == forbidden {
			t.Errorf("internal/web reaches the DEM client: %s", strings.Join(chain, " → "))
			return
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(pkg, modulePath), "/")
		bp, err := build.ImportDir(filepath.Join(root, filepath.FromSlash(rel)), 0)
		if err != nil {
			t.Fatalf("reading %s: %v", pkg, err)
		}
		for _, imp := range bp.Imports {
			if imp == modulePath || strings.HasPrefix(imp, modulePath+"/") {
				walk(imp, chain)
			}
		}
	}
	walk(modulePath+"/internal/web", nil)

	// Guard the guard: if the walk stopped resolving module packages, it would
	// pass vacuously.
	if !seen[modulePath+"/internal/stats"] {
		t.Fatalf("the walk never reached internal/stats; visited %v", seen)
	}
}
