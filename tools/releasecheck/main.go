package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
)

type releaseJSON struct {
	Assets []releaseAsset `json:"assets"`
}

type releaseAsset struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type updateManifest struct {
	Version   string        `json:"version"`
	URL       string        `json:"url"`
	Size      int64         `json:"size"`
	Signature string        `json:"signature"`
	Deltas    []updateDelta `json:"deltas"`
}

type updateDelta struct {
	From      string `json:"from"`
	URL       string `json:"url"`
	Size      int64  `json:"size"`
	Signature string `json:"signature"`
}

type checkOptions struct {
	Tag          string
	AssetsPath   string
	FilesDir     string
	Signing      bool
	AllowPartial bool
	VerifyHashes bool
}

func requiredAssets(ver string, allowPartial bool) (core []string, macOS []string, sums []string) {
	core = []string{
		fmt.Sprintf("vsgo_%s_amd64.deb", ver),
		fmt.Sprintf("vsgo-%s-1.x86_64.rpm", ver),
		fmt.Sprintf("vsgo-%s-linux-amd64.tar.gz", ver),
		"vsgo.exe",
		fmt.Sprintf("vsgo-setup-%s-amd64.exe", ver),
		fmt.Sprintf("vsgo-%s-windows-amd64.tar.gz", ver),
		fmt.Sprintf("vsgo-%s-darwin-arm64.tar.gz", ver),
	}
	macOS = []string{
		fmt.Sprintf("vsgo-%s-arm64.dmg", ver),
		fmt.Sprintf("vsgo-%s-arm64.pkg", ver),
	}
	sums = []string{
		"SHA256SUMS-linux.txt",
		"SHA256SUMS-windows.txt",
	}
	if !allowPartial {
		sums = append(sums, "SHA256SUMS-macos.txt")
	}
	return core, macOS, sums
}

func requiredManifests() []string {
	return []string{
		"update-linux-amd64.json",
		"update-windows-amd64.json",
		"update-darwin-arm64.json",
	}
}

func urlBaseName(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("invalid url %q: %w", raw, err)
	}
	base := path.Base(u.Path)
	if base == "" || base == "." || base == "/" {
		return "", fmt.Errorf("url %q has no asset filename", raw)
	}
	return base, nil
}

func verifyChecksumFile(sumPath string, assets map[string]releaseAsset, filesDir string, requireLocal bool) error {
	f, err := os.Open(sumPath)
	if err != nil {
		return fmt.Errorf("open %s: %w", filepath.Base(sumPath), err)
	}
	defer f.Close()

	var errs []error
	lines := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			errs = append(errs, fmt.Errorf("%s: malformed checksum line %q", filepath.Base(sumPath), line))
			continue
		}
		wantHex := strings.ToLower(fields[0])
		name := strings.TrimPrefix(fields[1], "*")
		if len(wantHex) != 64 {
			errs = append(errs, fmt.Errorf("%s: invalid sha256 digest for %s", filepath.Base(sumPath), name))
			continue
		}
		if _, err := hex.DecodeString(wantHex); err != nil {
			errs = append(errs, fmt.Errorf("%s: invalid hex digest for %s: %w", filepath.Base(sumPath), name, err))
			continue
		}
		lines++
		a, ok := assets[name]
		if !ok {
			errs = append(errs, fmt.Errorf("%s: referenced asset %q missing from release", filepath.Base(sumPath), name))
			continue
		}
		if a.Size <= 0 {
			errs = append(errs, fmt.Errorf("%s: referenced asset %q is empty (size=%d)", filepath.Base(sumPath), name, a.Size))
		}
		localPath := filepath.Join(filesDir, name)
		lf, err := os.Open(localPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) && !requireLocal {
				continue
			}
			errs = append(errs, fmt.Errorf("%s: open %s: %w", filepath.Base(sumPath), name, err))
			continue
		}
		h := sha256.New()
		_, copyErr := io.Copy(h, lf)
		closeErr := lf.Close()
		if copyErr != nil || closeErr != nil {
			errs = append(errs, fmt.Errorf("%s: hash %s failed: %v", filepath.Base(sumPath), name, errors.Join(copyErr, closeErr)))
			continue
		}
		gotHex := hex.EncodeToString(h.Sum(nil))
		if gotHex != wantHex {
			errs = append(errs, fmt.Errorf("%s: sha256 mismatch for %s: got %s, want %s", filepath.Base(sumPath), name, gotHex, wantHex))
		}
	}
	if err := sc.Err(); err != nil {
		errs = append(errs, fmt.Errorf("read %s: %w", filepath.Base(sumPath), err))
	}
	if lines == 0 {
		errs = append(errs, fmt.Errorf("%s: contains no checksum entries", filepath.Base(sumPath)))
	}
	return errors.Join(errs...)
}

func verifyManifest(manifestPath string, ver string, assets map[string]releaseAsset) error {
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", filepath.Base(manifestPath), err)
	}
	var m updateManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return fmt.Errorf("parse %s: %w", filepath.Base(manifestPath), err)
	}
	var errs []error
	label := filepath.Base(manifestPath)
	if m.Version != ver {
		errs = append(errs, fmt.Errorf("%s: version=%q, want %q", label, m.Version, ver))
	}
	if m.Signature == "" {
		errs = append(errs, fmt.Errorf("%s: missing archive signature", label))
	}
	archiveName, err := urlBaseName(m.URL)
	if err != nil {
		errs = append(errs, fmt.Errorf("%s: archive %w", label, err))
	} else {
		checkRef(&errs, label, archiveName, m.Size, assets)
	}
	for i, d := range m.Deltas {
		if d.Signature == "" {
			errs = append(errs, fmt.Errorf("%s: delta[%d] missing signature", label, i))
		}
		dName, err := urlBaseName(d.URL)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: delta[%d] %w", label, i, err))
			continue
		}
		checkRef(&errs, label, dName, d.Size, assets)
	}
	return errors.Join(errs...)
}

func checkRef(errs *[]error, label, name string, wantSize int64, assets map[string]releaseAsset) {
	a, ok := assets[name]
	if !ok {
		*errs = append(*errs, fmt.Errorf("%s: referenced asset %q missing from release", label, name))
		return
	}
	if a.Size <= 0 {
		*errs = append(*errs, fmt.Errorf("%s: referenced asset %q is empty (size=%d)", label, name, a.Size))
		return
	}
	if wantSize > 0 && a.Size != wantSize {
		*errs = append(*errs, fmt.Errorf("%s: asset %q size mismatch: release=%d manifest=%d", label, name, a.Size, wantSize))
	}
}

func verifyRelease(opts checkOptions) (warnings []string, err error) {
	ver := strings.TrimPrefix(strings.TrimSpace(opts.Tag), "v")
	if ver == "" {
		return nil, errors.New("empty release tag/version")
	}
	rawAssets, err := os.ReadFile(opts.AssetsPath)
	if err != nil {
		return nil, fmt.Errorf("read assets json: %w", err)
	}
	var rj releaseJSON
	if err := json.Unmarshal(rawAssets, &rj); err != nil {
		return nil, fmt.Errorf("parse assets json: %w", err)
	}
	assets := make(map[string]releaseAsset, len(rj.Assets))
	for _, a := range rj.Assets {
		assets[a.Name] = a
	}

	core, macOS, sums := requiredAssets(ver, opts.AllowPartial)
	required := append([]string{}, core...)
	if !opts.AllowPartial {
		required = append(required, macOS...)
	}
	required = append(required, sums...)
	if opts.Signing {
		required = append(required, requiredManifests()...)
	}

	var errs []error
	for _, name := range required {
		a, ok := assets[name]
		if !ok {
			errs = append(errs, fmt.Errorf("missing required asset %q", name))
			continue
		}
		if a.Size <= 0 {
			errs = append(errs, fmt.Errorf("required asset %q is empty (size=%d)", name, a.Size))
		}
	}

	if opts.AllowPartial {
		for _, name := range append(append([]string{}, macOS...), "SHA256SUMS-macos.txt") {
			if _, ok := assets[name]; !ok {
				warnings = append(warnings, fmt.Sprintf("partial release: macOS asset %q omitted", name))
			}
		}
	}

	for _, sumName := range sums {
		if _, ok := assets[sumName]; !ok {
			continue
		}
		if err := verifyChecksumFile(filepath.Join(opts.FilesDir, sumName), assets, opts.FilesDir, opts.VerifyHashes); err != nil {
			errs = append(errs, err)
		}
	}

	if opts.Signing {
		for _, mName := range requiredManifests() {
			if _, ok := assets[mName]; !ok {
				continue
			}
			if err := verifyManifest(filepath.Join(opts.FilesDir, mName), ver, assets); err != nil {
				errs = append(errs, err)
			}
		}
	}

	return warnings, errors.Join(errs...)
}

func main() {
	tag := flag.String("tag", "", "release tag (e.g. v2.0.0)")
	assetsPath := flag.String("assets", "", "path to gh release view --json assets output")
	filesDir := flag.String("dir", ".", "directory containing downloaded SHA256SUMS-*.txt and update-*.json")
	signing := flag.Bool("signing", false, "require and verify update-*.json manifests")
	allowPartial := flag.Bool("allow-partial", false, "allow macOS .dmg/.pkg assets to be omitted (explicit partial release)")
	verifyHashes := flag.Bool("verify-hashes", false, "require every checksummed asset to exist in -dir and verify its SHA-256")
	flag.Parse()

	warnings, err := verifyRelease(checkOptions{
		Tag:          *tag,
		AssetsPath:   *assetsPath,
		FilesDir:     *filesDir,
		Signing:      *signing,
		AllowPartial: *allowPartial,
		VerifyHashes: *verifyHashes,
	})
	for _, w := range warnings {
		fmt.Fprintln(os.Stderr, "::warning::"+w)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("releasecheck ok: tag=%s signing=%v allow-partial=%v\n", *tag, *signing, *allowPartial)
}
