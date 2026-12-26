package inspect

import (
	"bytes"
	"context"
	"debug/elf"
	"debug/pe"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// Decode fixed-size records only. Avoid general-purpose loaders that allocate
// from counts in an untrusted file or follow references to other files.
const sectionLimit = 128

func binaryInfo(ctx context.Context, file *os.File, src *io.SectionReader, native bool, limits Limits) (string, error) {
	var h [64]byte
	n, readErr := src.ReadAt(h[:], 0)
	if readErr != nil && readErr != io.EOF {
		return "", readErr
	}
	var err error
	var text, format string
	switch {
	case bytes.HasPrefix(h[:n], []byte(elf.ELFMAG)):
		format = "ELF"
		text, err = elfInfo(src, h[:n])
	case n == len(h) && string(h[:2]) == "MZ":
		pos := int64(binary.LittleEndian.Uint32(h[60:]))
		var sig [4]byte
		if _, e := src.ReadAt(sig[:], pos); e == nil && string(sig[:]) == "PE\x00\x00" {
			format = "PE"
			text, err = peInfo(src, pos+4)
		}
	}
	if err != nil {
		return "", err
	}
	if native {
		if format == "" {
			return "", errors.New("native analysis requires ELF or PE")
		}
		return runNative(ctx, file, format, limits)
	}
	if format == "" {
		return fmt.Sprintf("Generic binary, size=%d bytes. Use hex_view or strings_view to select a byte range.", src.Size()), nil
	}
	return text, nil
}

func elfInfo(src *io.SectionReader, header []byte) (string, error) {
	if len(header) < 52 {
		return "", errors.New("truncated ELF header")
	}
	var order binary.ByteOrder
	switch elf.Data(header[elf.EI_DATA]) {
	case elf.ELFDATA2LSB:
		order = binary.LittleEndian
	case elf.ELFDATA2MSB:
		order = binary.BigEndian
	default:
		return "", errors.New("invalid ELF byte order")
	}
	class := elf.Class(header[elf.EI_CLASS])
	var entry, table uint64
	var fields []byte
	var recordSize int
	switch class {
	case elf.ELFCLASS32:
		entry, table, fields = uint64(order.Uint32(header[24:])), uint64(order.Uint32(header[32:])), header[46:]
		recordSize = binary.Size(elf.Section32{})
	case elf.ELFCLASS64:
		if len(header) < 64 {
			return "", errors.New("truncated ELF64 header")
		}
		entry, table, fields = order.Uint64(header[24:]), order.Uint64(header[40:]), header[58:]
		recordSize = binary.Size(elf.Section64{})
	default:
		return "", errors.New("invalid ELF class")
	}
	stride, count, index := uint64(order.Uint16(fields)), uint64(order.Uint16(fields[2:])), uint64(order.Uint16(fields[4:]))
	var out strings.Builder
	fmt.Fprintf(&out, "%s %s %s %s entry=%#x sections=%d\n", class, order,
		elf.Type(order.Uint16(header[16:])), elf.Machine(order.Uint16(header[18:])), entry, count)
	if count == 0 {
		if table != 0 {
			out.WriteString("Extended section numbering omitted.\n")
		}
		return out.String(), nil
	}
	size := uint64(src.Size())
	if stride < uint64(recordSize) || table > size || count*stride > size-table {
		return "", errors.New("invalid ELF section table")
	}
	section := func(i uint64) (elf.Section64, error) {
		record := io.NewSectionReader(src, int64(table+i*stride), int64(stride))
		var s elf.Section64
		if class == elf.ELFCLASS32 {
			var r elf.Section32
			err := binary.Read(record, order, &r)
			return elf.Section64{Name: r.Name, Type: r.Type, Addr: uint64(r.Addr), Off: uint64(r.Off), Size: uint64(r.Size)}, err
		}
		err := binary.Read(record, order, &s)
		return s, err
	}
	var names elf.Section64
	if index > 0 && index < count {
		var err error
		names, err = section(index)
		if err != nil || names.Off > size || names.Size > size-names.Off {
			return "", errors.New("invalid ELF section names")
		}
	}
	for i := range min(count, sectionLimit) {
		s, err := section(i)
		if err != nil {
			return "", err
		}
		var name []byte
		if pos := uint64(s.Name); pos < names.Size {
			buf := make([]byte, min(128, names.Size-pos))
			if _, err := src.ReadAt(buf, int64(names.Off+pos)); err != nil {
				return "", err
			}
			name, _, _ = bytes.Cut(buf, []byte{0})
		}
		fmt.Fprintf(&out, "[%d] %q %s address=%#x offset=%#x size=%#x\n", i, name, elf.SectionType(s.Type), s.Addr, s.Off, s.Size)
	}
	if count > sectionLimit {
		out.WriteString("[section list truncated]\n")
	}
	return out.String(), nil
}

func peInfo(src *io.SectionReader, pos int64) (string, error) {
	order := binary.LittleEndian
	if _, err := src.Seek(pos, io.SeekStart); err != nil {
		return "", err
	}
	var h pe.FileHeader
	if err := binary.Read(src, order, &h); err != nil {
		return "", fmt.Errorf("PE header: %w", err)
	}
	var opt [32]byte
	if h.SizeOfOptionalHeader < uint16(len(opt)) {
		return "", errors.New("missing PE optional header")
	}
	if _, err := io.ReadFull(src, opt[:]); err != nil {
		return "", fmt.Errorf("PE optional header: %w", err)
	}
	var format string
	var base uint64
	switch order.Uint16(opt[:]) {
	case 0x10b:
		format, base = "PE32", uint64(order.Uint32(opt[28:]))
	case 0x20b:
		format, base = "PE32+", order.Uint64(opt[24:])
	default:
		return "", errors.New("unknown PE optional header")
	}
	table, err := src.Seek(int64(h.SizeOfOptionalHeader)-int64(len(opt)), io.SeekCurrent)
	if err != nil || int64(h.NumberOfSections)*int64(binary.Size(pe.SectionHeader32{})) > src.Size()-table {
		return "", errors.New("invalid PE section table")
	}
	machine := map[uint16]string{pe.IMAGE_FILE_MACHINE_I386: "x86", pe.IMAGE_FILE_MACHINE_AMD64: "x86-64",
		pe.IMAGE_FILE_MACHINE_ARM64: "ARM64", pe.IMAGE_FILE_MACHINE_ARMNT: "ARM"}[h.Machine]
	var out strings.Builder
	fmt.Fprintf(&out, "%s %s machine=%#x base=%#x entryRVA=%#x sections=%d\n", format, machine, h.Machine, base, order.Uint32(opt[16:]), h.NumberOfSections)
	for i := range min(h.NumberOfSections, sectionLimit) {
		var s pe.SectionHeader32
		if err := binary.Read(src, order, &s); err != nil {
			return "", err
		}
		name, _, _ := bytes.Cut(s.Name[:], []byte{0})
		fmt.Fprintf(&out, "[%d] %q RVA=%#x virtualSize=%#x offset=%#x rawSize=%#x\n", i, name, s.VirtualAddress, s.VirtualSize, s.PointerToRawData, s.SizeOfRawData)
	}
	if h.NumberOfSections > sectionLimit {
		out.WriteString("[section list truncated]\n")
	}
	return out.String(), nil
}
