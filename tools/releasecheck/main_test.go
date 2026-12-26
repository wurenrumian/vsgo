package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func buildFixture(t *testing.T, ver string, includeMac, includeSigning bool) (string, string, map[string]int64) {
	t.Helper()
	dir := t.TempDir()
	sizes := map[string]int64{
		fmt.Sprintf("vsgo_%s_amd64.deb", ver):          100,
		fmt.Sprintf("vsgo-%s-1.x86_64.rpm", ver):       100,
		fmt.Sprintf("vsgo-%s-linux-amd64.tar.gz", ver): 100,
		"vsgo.exe": 200,
		fmt.Sprintf("vsgo-setup-%s-amd64.exe", ver):      200,
		fmt.Sprintf("vsgo-%s-windows-amd64.tar.gz", ver): 200,
		fmt.Sprintf("vsgo-%s-darwin-arm64.tar.gz", ver):  150,
	}
	if includeMac {
		sizes[fmt.Sprintf("vsgo-%s-arm64.dmg", ver)] = 180
		sizes[fmt.Sprintf("vsgo-%s-arm64.pkg", ver)] = 170
	}

	writeFile(t, dir, "SHA256SUMS-linux.txt", fmt.Sprintf("%s  vsgo_%s_amd64.deb\n%s  vsgo-%s-1.x86_64.rpm\n%s  vsgo-%s-linux-amd64.tar.gz\n",
		sha256Hex("deb"), ver, sha256Hex("rpm"), ver, sha256Hex("ltgz"), ver))
	writeFile(t, dir, "SHA256SUMS-windows.txt", fmt.Sprintf("%s  vsgo.exe\n%s  vsgo-setup-%s-amd64.exe\n%s  vsgo-%s-windows-amd64.tar.gz\n",
		sha256Hex("exe"), sha256Hex("setup"), ver, sha256Hex("wtgz"), ver))
	sizes["SHA256SUMS-linux.txt"] = 10
	sizes["SHA256SUMS-windows.txt"] = 10
	if includeMac {
		writeFile(t, dir, "SHA256SUMS-macos.txt", fmt.Sprintf("%s  vsgo-%s-arm64.dmg\n%s  vsgo-%s-arm64.pkg\n",
			sha256Hex("dmg"), ver, sha256Hex("pkg"), ver))
		sizes["SHA256SUMS-macos.txt"] = 10
	}

	if includeSigning {
		deltaWin := fmt.Sprintf("vsgo-1.7.0-to-%s-windows-amd64.delta", ver)
		sizes[deltaWin] = 50
		plats := []struct {
			name   string
			target string
			size   int64
			deltas []updateDelta
		}{
			{"linux-amd64", fmt.Sprintf("vsgo-%s-linux-amd64.tar.gz", ver), 100, nil},
			{"windows-amd64", fmt.Sprintf("vsgo-%s-windows-amd64.tar.gz", ver), 200, []updateDelta{
				{From: "1.7.0", URL: "https://example.com/" + deltaWin, Size: 50, Signature: "sig"},
			}},
			{"darwin-arm64", fmt.Sprintf("vsgo-%s-darwin-arm64.tar.gz", ver), 150, nil},
		}
		for _, p := range plats {
			m := updateManifest{
				Version:   ver,
				URL:       "https://example.com/" + p.target,
				Size:      p.size,
				Signature: "sig",
				Deltas:    p.deltas,
			}
			b, _ := json.Marshal(m)
			mName := "update-" + p.name + ".json"
			writeFile(t, dir, mName, string(b))
			sizes[mName] = int64(len(b))
		}
	}

	assetsPath := filepath.Join(dir, "assets.json")
	writeAssetsJSON(t, assetsPath, sizes)
	return dir, assetsPath, sizes
}

func writeAssetsJSON(t *testing.T, path string, sizes map[string]int64) {
	t.Helper()
	var rj releaseJSON
	for name, size := range sizes {
		rj.Assets = append(rj.Assets, releaseAsset{Name: name, Size: size})
	}
	b, err := json.Marshal(rj)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyReleaseAllPresent(t *testing.T) {
	dir, assetsPath, _ := buildFixture(t, "2.0.0", true, true)
	warnings, err := verifyRelease(checkOptions{
		Tag:        "v2.0.0",
		AssetsPath: assetsPath,
		FilesDir:   dir,
		Signing:    true,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
}

func TestVerifyReleaseMissingAndEmptyAssetsFail(t *testing.T) {
	t.Run("missing_macos_without_partial", func(t *testing.T) {
		dir, assetsPath, _ := buildFixture(t, "2.0.0", false, false)
		_, err := verifyRelease(checkOptions{Tag: "v2.0.0", AssetsPath: assetsPath, FilesDir: dir})
		if err == nil || !strings.Contains(err.Error(), "vsgo-2.0.0-arm64.dmg") {
			t.Fatalf("want missing dmg error, got: %v", err)
		}
	})

	t.Run("zero_byte_asset", func(t *testing.T) {
		dir, assetsPath, sizes := buildFixture(t, "2.0.0", true, false)
		sizes["vsgo.exe"] = 0
		writeAssetsJSON(t, assetsPath, sizes)
		_, err := verifyRelease(checkOptions{Tag: "v2.0.0", AssetsPath: assetsPath, FilesDir: dir})
		if err == nil || !strings.Contains(err.Error(), "vsgo.exe") {
			t.Fatalf("want empty vsgo.exe error, got: %v", err)
		}
	})

	t.Run("partial_allows_missing_macos_with_warning", func(t *testing.T) {
		dir, assetsPath, _ := buildFixture(t, "2.0.0", false, true)
		warnings, err := verifyRelease(checkOptions{
			Tag:          "v2.0.0",
			AssetsPath:   assetsPath,
			FilesDir:     dir,
			Signing:      true,
			AllowPartial: true,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(warnings) == 0 {
			t.Fatal("expected partial release warning")
		}
	})
}

func TestVerifyReleaseChecksumAndManifestFailures(t *testing.T) {
	t.Run("local_checksum_mismatch", func(t *testing.T) {
		dir, assetsPath, _ := buildFixture(t, "2.0.0", true, false)
		writeFile(t, dir, "vsgo.exe", "corrupted")
		_, err := verifyRelease(checkOptions{Tag: "v2.0.0", AssetsPath: assetsPath, FilesDir: dir})
		if err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
			t.Fatalf("want sha256 mismatch error, got: %v", err)
		}
	})

	t.Run("manifest_missing_delta", func(t *testing.T) {
		dir, assetsPath, sizes := buildFixture(t, "2.0.0", true, true)
		delete(sizes, "vsgo-1.7.0-to-2.0.0-windows-amd64.delta")
		writeAssetsJSON(t, assetsPath, sizes)
		_, err := verifyRelease(checkOptions{Tag: "v2.0.0", AssetsPath: assetsPath, FilesDir: dir, Signing: true})
		if err == nil || !strings.Contains(err.Error(), "delta") {
			t.Fatalf("want missing delta error, got: %v", err)
		}
	})

	t.Run("manifest_size_mismatch", func(t *testing.T) {
		dir, assetsPath, sizes := buildFixture(t, "2.0.0", true, true)
		sizes["vsgo-2.0.0-linux-amd64.tar.gz"] = 999
		writeAssetsJSON(t, assetsPath, sizes)
		_, err := verifyRelease(checkOptions{Tag: "v2.0.0", AssetsPath: assetsPath, FilesDir: dir, Signing: true})
		if err == nil || !strings.Contains(err.Error(), "size mismatch") {
			t.Fatalf("want size mismatch error, got: %v", err)
		}
	})

	t.Run("verify_hashes_requires_local_files", func(t *testing.T) {
		dir, assetsPath, _ := buildFixture(t, "2.0.0", true, false)
		_, err := verifyRelease(checkOptions{Tag: "v2.0.0", AssetsPath: assetsPath, FilesDir: dir, VerifyHashes: true})
		if err == nil || !strings.Contains(err.Error(), "vsgo.exe") {
			t.Fatalf("want missing local file error under VerifyHashes, got: %v", err)
		}
	})
}
