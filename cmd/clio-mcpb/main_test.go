package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"debug/macho"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// thinMachO is the smallest file debug/macho accepts: a 64-bit header with no
// load commands, padded so slices differ in length.
func thinMachO(cpu macho.Cpu, sub uint32, pad int) []byte {
	b := make([]byte, 32+pad)
	binary.LittleEndian.PutUint32(b[0:], macho.Magic64)
	binary.LittleEndian.PutUint32(b[4:], uint32(cpu))
	binary.LittleEndian.PutUint32(b[8:], sub)
	binary.LittleEndian.PutUint32(b[12:], uint32(macho.TypeExec))
	for i := 32; i < len(b); i++ {
		b[i] = byte(cpu)
	}
	return b
}

func TestUniversalBinaryHoldsEachSlice(t *testing.T) {
	amd := thinMachO(macho.CpuAmd64, 3, 100)
	arm := thinMachO(macho.CpuArm64, 0, 20000)
	out, err := universalBinary(amd, arm)
	if err != nil {
		t.Fatal(err)
	}
	fat, err := macho.NewFatFile(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("output is not a fat Mach-O file: %v", err)
	}
	if len(fat.Arches) != 2 {
		t.Fatalf("got %d slices, want 2", len(fat.Arches))
	}
	for i, want := range [][]byte{amd, arm} {
		a := fat.Arches[i]
		if a.Offset%16384 != 0 || a.Align != 14 {
			t.Errorf("slice %d: offset %d, align 2^%d; want a 16384-byte boundary and align 2^14", i, a.Offset, a.Align)
		}
		if got := out[a.Offset : a.Offset+a.Size]; !bytes.Equal(got, want) {
			t.Errorf("slice %d bytes differ from the input", i)
		}
	}
	if fat.Arches[0].Cpu != macho.CpuAmd64 || fat.Arches[1].Cpu != macho.CpuArm64 {
		t.Errorf("cpu types = %v, %v", fat.Arches[0].Cpu, fat.Arches[1].Cpu)
	}
}

func TestUniversalBinaryRejectsNonMachO(t *testing.T) {
	if _, err := universalBinary([]byte("MZ not a mach-o file, long enough to read a header from")); err == nil {
		t.Fatal("want an error for a non-Mach-O slice")
	}
}

func TestFill(t *testing.T) {
	got, err := fill(`{"v":"@VERSION@","dir":"${__dirname}"}`, "@VERSION@", "1.2.3")
	if err != nil || got != `{"v":"1.2.3","dir":"${__dirname}"}` {
		t.Fatalf("fill = %q, %v", got, err)
	}
	if _, err := fill(`{"v":"@VERSION@","s":"@SHA256@"}`, "@VERSION@", "1.2.3"); err == nil {
		t.Error("want an error for a placeholder left unfilled")
	}
	if _, err := fill(`{}`, "@VERSION@", "1.2.3"); err == nil {
		t.Error("want an error for a placeholder the template lacks")
	}
}

func TestRunWritesBundleAndServerJSON(t *testing.T) {
	dist := t.TempDir()
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dist, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(darwinAMD64, thinMachO(macho.CpuAmd64, 3, 10))
	write(darwinARM64, thinMachO(macho.CpuArm64, 0, 10))
	winBinary := []byte("MZ windows binary")
	write(windowsAMD64, winBinary)

	if err := run("v1.2.3", dist); err != nil {
		t.Fatal(err)
	}
	bundle, err := os.ReadFile(filepath.Join(dist, "clio.mcpb"))
	if err != nil {
		t.Fatal(err)
	}
	if err := run("1.2.3", dist); err != nil {
		t.Fatal(err)
	}
	again, _ := os.ReadFile(filepath.Join(dist, "clio.mcpb"))
	if !bytes.Equal(bundle, again) {
		t.Error("a second run over the same binaries gave different bundle bytes")
	}

	zr, err := zip.NewReader(bytes.NewReader(bundle), int64(len(bundle)))
	if err != nil {
		t.Fatal(err)
	}
	modes := map[string]os.FileMode{}
	var manifest struct {
		Version string `json:"version"`
		Server  struct {
			EntryPoint string `json:"entry_point"`
		} `json:"server"`
	}
	content := map[string][]byte{}
	for _, f := range zr.File {
		modes[f.Name] = f.Mode().Perm()
		if want := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC); !f.Modified.Equal(want) {
			t.Errorf("%s is stamped %v, want the fixed %v", f.Name, f.Modified, want)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		content[f.Name], err = io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := json.Unmarshal(content["manifest.json"], &manifest); err != nil {
		t.Fatalf("manifest.json: %v", err)
	}
	if !bytes.Equal(content["server/clio.exe"], winBinary) {
		t.Error("server/clio.exe is not the Windows binary")
	}
	if fat, err := macho.NewFatFile(bytes.NewReader(content["server/clio"])); err != nil {
		t.Errorf("server/clio is not a universal Mach-O file: %v", err)
	} else if len(fat.Arches) != 2 {
		t.Errorf("server/clio has %d slices, want 2", len(fat.Arches))
	}
	if modes["server/clio"] != 0o755 || modes["server/clio.exe"] != 0o755 || modes["manifest.json"] != 0o644 {
		t.Errorf("entry modes = %v", modes)
	}
	if manifest.Version != "1.2.3" {
		t.Errorf("manifest version = %q, want 1.2.3", manifest.Version)
	}
	if _, ok := modes[manifest.Server.EntryPoint]; !ok {
		t.Errorf("manifest entry_point %q is not in the bundle", manifest.Server.EntryPoint)
	}

	var server struct {
		Version  string `json:"version"`
		Packages []struct {
			Identifier string `json:"identifier"`
			FileSha256 string `json:"fileSha256"`
		} `json:"packages"`
	}
	raw, _ := os.ReadFile(filepath.Join(dist, "server.json"))
	if err := json.Unmarshal(raw, &server); err != nil {
		t.Fatalf("server.json: %v", err)
	}
	if server.Version != "1.2.3" || len(server.Packages) != 1 {
		t.Fatalf("server.json = %s", raw)
	}
	if want := "/releases/download/v1.2.3/clio.mcpb"; !strings.HasSuffix(server.Packages[0].Identifier, want) {
		t.Errorf("identifier = %q, want suffix %q", server.Packages[0].Identifier, want)
	}
	sum := sha256.Sum256(bundle)
	if got, want := server.Packages[0].FileSha256, hex.EncodeToString(sum[:]); got != want {
		t.Errorf("fileSha256 = %s, bundle hashes to %s", got, want)
	}
}

func TestRunFailsWithoutBinaries(t *testing.T) {
	if err := run("1.2.3", t.TempDir()); err == nil {
		t.Fatal("want an error when the release binaries are missing")
	}
}
