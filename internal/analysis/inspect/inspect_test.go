package inspect

import (
	"bytes"
	"context"
	"debug/elf"
	"debug/pe"
	"encoding/binary"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestInspect(t *testing.T) {
	limits := Limits{DefaultLines: 4, MaxLines: 10, MaxBytes: 4096, MaxMemoryMiB: 512, TempSpaceMiB: 1, Deduplicate: true}
	open := func(t *testing.T, data []byte) *os.File {
		t.Helper()
		file := filepath.Join(t.TempDir(), "sample")
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		return f
	}
	check := func(t *testing.T, f *os.File, name string, args Args, contains string) {
		t.Helper()
		got, err := Run(t.Context(), name, f, args, limits)
		if err != nil || !strings.Contains(got.Text, contains) {
			t.Fatalf("%s expected %q, got %q, %v", name, contains, got.Text, err)
		}
	}
	t.Run("line controls and literal matching", func(t *testing.T) {
		f := open(t, []byte("init\r\nwarn.*\nwarn.*\nwarn\nend"))
		check(t, f, "read", Args{StartLine: 2, Lines: 2}, "2: warn.*\n3: warn.*\n")
		check(t, f, "log_view", Args{}, "2: warn.*\n[repeated 1 more times]\n4: warn")
		check(t, f, "grep", Args{Query: ".*", StartLine: 3}, "3: warn.*")
		check(t, f, "grep", Args{Query: "^warn"}, "No matching lines")
		for _, a := range []Args{{}, {Lines: 11, Query: "x"}, {StartLine: -1, Query: "x"}, {Native: true, Query: "x"}} {
			if _, err := Run(t.Context(), "grep", f, a, limits); err == nil {
				t.Fatalf("accepted invalid args %+v", a)
			}
		}
		small := limits
		small.MaxBytes = 17
		got, err := Run(t.Context(), "read", open(t, []byte("多字节文本截断")), Args{}, small)
		if err != nil || !utf8.ValidString(got.Text) || len(got.Text) > small.MaxBytes || !strings.HasSuffix(got.Text, "[truncated]") {
			t.Fatalf("bad clipping: %q, %v", got.Text, err)
		}
	})
	t.Run("bounded bytes and cancellation", func(t *testing.T) {
		f := open(t, []byte("\x00\x01abcd\xff\x00"))
		check(t, f, "binary_info", Args{}, "Generic binary, size=8")
		check(t, f, "strings_view", Args{}, "00000002  abcd")
		check(t, f, "hex_view", Args{Offset: 2, Length: 2}, "00000002  61 62")
		check(t, open(t, []byte("abc")), "file_info", Args{}, "sha256=ba7816bf8f01cfea")
		for _, tool := range []string{"read", "bash", "binary_info", "hex_view", "strings_view", "view_image"} {
			a := Args{Length: limits.MaxBytes + 1, Native: tool == "binary_info"}
			if _, err := Run(t.Context(), tool, f, a, limits); err == nil {
				t.Fatalf("accepted unsupported %s request", tool)
			}
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := Run(ctx, "file_info", f, Args{}, limits); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel returned %v", err)
		}
	})
	t.Run("fixed ELF and PE records", func(t *testing.T) {
		var sample bytes.Buffer
		put := func(v any) {
			if err := binary.Write(&sample, binary.LittleEndian, v); err != nil {
				t.Fatal(err)
			}
		}
		h := elf.Header64{Machine: uint16(elf.EM_X86_64), Shoff: 64, Shentsize: 64, Shnum: 2, Shstrndx: 1}
		copy(h.Ident[:], "\x7fELF\x02\x01")
		put(h)
		put(elf.Section64{Name: 1, Addr: 0x1000, Type: uint32(elf.SHT_PROGBITS)})
		put(elf.Section64{Off: 192, Size: 7})
		sample.WriteString("\x00.text\x00")
		check(t, open(t, sample.Bytes()), "binary_info", Args{}, `".text" SHT_PROGBITS address=0x1000`)
		for _, data := range [][]byte{sample.Bytes()[:63], sample.Bytes()[:100], sample.Bytes()[:192]} {
			if _, err := Run(t.Context(), "binary_info", open(t, data), Args{}, limits); err == nil {
				t.Fatal("truncated ELF was accepted")
			}
		}
		sample.Reset()
		sample.WriteString("MZ")
		sample.Write(make([]byte, 58))
		put(uint32(64))
		sample.WriteString("PE\x00\x00")
		put(pe.FileHeader{Machine: pe.IMAGE_FILE_MACHINE_AMD64, NumberOfSections: 1, SizeOfOptionalHeader: 240})
		put(pe.OptionalHeader64{Magic: 0x20b, AddressOfEntryPoint: 0x1234})
		put(pe.SectionHeader32{Name: [8]byte{'.', 'd', 'a', 't', 'a'}, VirtualAddress: 0x2000})
		check(t, open(t, sample.Bytes()), "binary_info", Args{}, "entryRVA=0x1234 sections=1\n[0] \".data\" RVA=0x2000")
	})
	t.Run("image is a fresh metadata-free preview", func(t *testing.T) {
		var data bytes.Buffer
		if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 900, 20))); err != nil {
			t.Fatal(err)
		}
		data.WriteString("private trailer")
		got, err := Run(t.Context(), "view_image", open(t, data.Bytes()), Args{}, limits)
		if err != nil || got.MIME != "image/jpeg" || bytes.Contains(got.Image, []byte("private trailer")) {
			t.Fatalf("preview failed: %q, %v", got.Text, err)
		}
		info, err := jpeg.DecodeConfig(bytes.NewReader(got.Image))
		if err != nil || info.Width > 768 || len(got.Image) > limits.MaxBytes {
			t.Fatalf("preview limits: %+v, %v", info, err)
		}
	})
	t.Run("native analysis is sandboxed or fails closed", func(t *testing.T) {
		if runtime.GOOS != "linux" {
			t.Skip("Linux bubblewrap only")
		}
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(exe)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		got, err := Run(t.Context(), "binary_info", f, Args{Native: true}, limits)
		if err != nil {
			if got.Text != "" || !strings.Contains(err.Error(), "sandboxed ELF inspection failed") {
				t.Fatalf("unexpected native failure: %q, %v", got.Text, err)
			}
			t.Log(err)
		} else if !strings.Contains(got.Text, "ELF Header:") {
			t.Fatalf("expected readelf headers, got %q", got.Text)
		}
	})
}
