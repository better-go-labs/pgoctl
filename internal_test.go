package declick

import (
	"testing"

	"golang.org/x/tools/go/packages"
)

// TestImportBoundaries verifies that the face-recognition cluster
// (matching, vector, faceengine) is extractable without dependencies
// on uploads or gallery packages. Also verifies that domain layer
// imports only itself and nothing else from internal.
func TestImportBoundaries(t *testing.T) {
	cfg := &packages.Config{
		Mode: packages.NeedImports | packages.NeedTypes,
	}

	pkgs, err := packages.Load(cfg, "./...")
	if err != nil {
		t.Fatalf("failed to load packages: %v", err)
	}

	// Define boundary rules
	rules := map[string][]string{
		"github.com/gyanesh-m/declick/internal/matching": {
			"github.com/gyanesh-m/declick/internal/uploads",
			"github.com/gyanesh-m/declick/internal/gallery",
			"github.com/gyanesh-m/declick/internal/httpapi",
			"github.com/gyanesh-m/declick/internal/auth",
			"github.com/gyanesh-m/declick/internal/collections",
		},
		"github.com/gyanesh-m/declick/internal/vector": {
			"github.com/gyanesh-m/declick/internal/uploads",
			"github.com/gyanesh-m/declick/internal/gallery",
			"github.com/gyanesh-m/declick/internal/httpapi",
			"github.com/gyanesh-m/declick/internal/auth",
			"github.com/gyanesh-m/declick/internal/collections",
		},
		"github.com/gyanesh-m/declick/internal/faceengine": {
			"github.com/gyanesh-m/declick/internal/uploads",
			"github.com/gyanesh-m/declick/internal/gallery",
			"github.com/gyanesh-m/declick/internal/httpapi",
			"github.com/gyanesh-m/declick/internal/auth",
			"github.com/gyanesh-m/declick/internal/collections",
		},
	}

	// Map to easily find packages by import path
	pkgMap := make(map[string]*packages.Package)
	for _, pkg := range pkgs {
		pkgMap[pkg.PkgPath] = pkg
	}

	// Check domain layer: should not import anything from internal/
	domainPkg := pkgMap["github.com/gyanesh-m/declick/internal/domain"]
	if domainPkg != nil {
		for imp := range domainPkg.Imports {
			if isInternalPackage(imp) && imp != "github.com/gyanesh-m/declick/internal/domain" {
				t.Errorf("internal/domain imports forbidden package: %s", imp)
			}
		}
	}

	// Check face-recognition cluster boundary rules
	for pkgPath, forbiddenImports := range rules {
		pkg := pkgMap[pkgPath]
		if pkg == nil {
			t.Logf("package %s not found, skipping", pkgPath)
			continue
		}

		for imp := range pkg.Imports {
			for _, forbidden := range forbiddenImports {
				if imp == forbidden {
					t.Errorf("%s imports forbidden package %s", pkgPath, forbidden)
				}
			}
		}
	}

	// Check that uploads and gallery do not import face-recognition cluster
	uploadPkg := pkgMap["github.com/gyanesh-m/declick/internal/uploads"]
	galleryPkg := pkgMap["github.com/gyanesh-m/declick/internal/gallery"]

	forbiddenForUploadGallery := []string{
		"github.com/gyanesh-m/declick/internal/matching",
		"github.com/gyanesh-m/declick/internal/vector",
		"github.com/gyanesh-m/declick/internal/faceengine",
	}

	for _, pkg := range []*packages.Package{uploadPkg, galleryPkg} {
		if pkg == nil {
			continue
		}
		for imp := range pkg.Imports {
			for _, forbidden := range forbiddenForUploadGallery {
				if imp == forbidden {
					t.Errorf("%s imports forbidden face-recognition package %s", pkg.PkgPath, forbidden)
				}
			}
		}
	}

	t.Logf("Import boundaries verified: domain isolated, face-recognition cluster extractable")
}

// isInternalPackage checks if a package path is under internal/
func isInternalPackage(pkgPath string) bool {
	return len(pkgPath) > len("github.com/gyanesh-m/declick/internal") &&
		pkgPath[:len("github.com/gyanesh-m/declick/internal")] == "github.com/gyanesh-m/declick/internal"
}
