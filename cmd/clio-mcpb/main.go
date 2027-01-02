// Command clio-mcpb is a release helper: it packs the binaries the release
// workflow built into an MCP Bundle (clio.mcpb, a zip with a manifest.json) and
// writes the server.json that describes that bundle to the MCP Registry.
//
//	go run ./cmd/clio-mcpb -version v0.33.0 -dist dist
//
// The same binaries packed with the same Go version give the same bundle bytes
// (the compressor's output may differ between Go versions), so the SHA-256 in
// server.json can be checked by running it again.
package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"debug/macho"
	_ "embed"
	"encoding/binary"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

//go:embed manifest.json
var manifestTemplate string

//go:embed server.json
var serverTemplate string

// The manifest can pick a binary per OS but not per CPU, so macOS gets one
// universal binary and Windows the amd64 build.
// debt: no Linux binary in the bundle (Linux has no universal-binary format);
// add one if an MCPB client on Linux appears.
const (
	darwinAMD64  = "clio-darwin-amd64"
	darwinARM64  = "clio-darwin-arm64"
	windowsAMD64 = "clio-windows-amd64.exe"
)

func main() {
	version := flag.String("version", "", "release version, with or without a leading v")
	dist := flag.String("dist", "dist", "directory holding the release binaries; clio.mcpb and server.json are written there")
	flag.Parse()
	if err := run(*version, *dist); err != nil {
		fmt.Fprintln(os.Stderr, "clio-mcpb:", err)
		os.Exit(1)
	}
}

func run(version, dist string) error {
	version = strings.TrimPrefix(version, "v")
	if version == "" {
		return fmt.Errorf("-version is required")
	}
	amd, err := os.ReadFile(filepath.Join(dist, darwinAMD64))
	if err != nil {
		return err
	}
	arm, err := os.ReadFile(filepath.Join(dist, darwinARM64))
	if err != nil {
		return err
	}
	win, err := os.ReadFile(filepath.Join(dist, windowsAMD64))
	if err != nil {
		return err
	}
	universal, err := universalBinary(amd, arm)
	if err != nil {
		return err
	}
	manifest, err := fill(manifestTemplate, "@VERSION@", version)
	if err != nil {
		return fmt.Errorf("manifest.json: %w", err)
	}
	bundle, err := zipBundle([]bundleFile{
		{"manifest.json", 0o644, []byte(manifest)},
		{"server/clio", 0o755, universal},
		{"server/clio.exe", 0o755, win},
	})
	if err != nil {
		return err
	}
	server, err := fill(serverTemplate, "@VERSION@", version, "@SHA256@", sha256Hex(bundle))
	if err != nil {
		return fmt.Errorf("server.json: %w", err)
	}
	if err := writeFile(filepath.Join(dist, "clio.mcpb"), bundle); err != nil {
		return err
	}
	return writeFile(filepath.Join(dist, "server.json"), []byte(server))
}

var placeholder = regexp.MustCompile(`@[A-Z0-9]+@`)

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// fill replaces each placeholder with its value. A placeholder the template
// lacks, or one left over afterwards, is an error.
func fill(tmpl string, pairs ...string) (string, error) {
	for i := 0; i < len(pairs); i += 2 {
		if !strings.Contains(tmpl, pairs[i]) {
			return "", fmt.Errorf("placeholder %s not found", pairs[i])
		}
		tmpl = strings.ReplaceAll(tmpl, pairs[i], pairs[i+1])
	}
	if left := placeholder.FindString(tmpl); left != "" {
		return "", fmt.Errorf("unfilled placeholder %s", left)
	}
	return tmpl, nil
}

// writeFile writes through a temporary file, so a failed run leaves no
// half-written bundle under the final name.
func writeFile(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// fatAlign is the slice alignment (as a power of two) lipo uses: the arm64 page size.
const fatAlign = 14

// universalBinary joins thin Mach-O executables into one fat file, as
// `lipo -create` does, so the release job does not need macOS tools.
func universalBinary(slices ...[]byte) ([]byte, error) {
	type arch struct{ cpu, sub, offset, size uint32 }
	archs := make([]arch, len(slices))
	offset := uint32(0)
	for i, s := range slices {
		f, err := macho.NewFile(bytes.NewReader(s))
		if err != nil {
			return nil, fmt.Errorf("slice %d is not a thin Mach-O file: %w", i, err)
		}
		offset = (offset>>fatAlign + 1) << fatAlign
		archs[i] = arch{uint32(f.Cpu), f.SubCpu, offset, uint32(len(s))}
		offset += uint32(len(s))
	}
	out := make([]byte, offset)
	binary.BigEndian.PutUint32(out[0:], macho.MagicFat)
	binary.BigEndian.PutUint32(out[4:], uint32(len(archs)))
	for i, a := range archs {
		h := out[8+20*i:]
		binary.BigEndian.PutUint32(h[0:], a.cpu)
		binary.BigEndian.PutUint32(h[4:], a.sub)
		binary.BigEndian.PutUint32(h[8:], a.offset)
		binary.BigEndian.PutUint32(h[12:], a.size)
		binary.BigEndian.PutUint32(h[16:], fatAlign)
		copy(out[a.offset:], slices[i])
	}
	return out, nil
}

type bundleFile struct {
	name string
	mode os.FileMode
	data []byte
}

// bundleTime is stamped on every entry so the zip does not depend on when it was built.
var bundleTime = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

func zipBundle(files []bundleFile) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		h := &zip.FileHeader{Name: f.name, Method: zip.Deflate, Modified: bundleTime}
		h.SetMode(f.mode)
		w, err := zw.CreateHeader(h)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(f.data); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
