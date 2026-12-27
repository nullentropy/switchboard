package main

import (
	"cmp"
	"fmt"
	"path"
	"strconv"
	"strings"

	"switchboard/repo"
	"switchboard/widget"
)

type blobSide struct {
	there bool
	size  int64
	image *widget.Image
}

type blobSides struct {
	kind     string
	old, new blobSide
}

var shownImageExts = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true}

func showsAsImage(name string) bool { return shownImageExts[strings.ToLower(path.Ext(name))] }

func fileKind(name string) string {
	if ext := strings.TrimPrefix(path.Ext(name), "."); ext != "" {
		return strings.ToUpper(ext) + " file"
	}
	return "Binary file"
}

func (c changes) blobSides(fd repo.FileDiff) (blobSides, error) {
	ops := opsOn(c.on)
	b := blobSides{kind: fileKind(fd.Path)}
	var err error
	if fd.Status != 'A' {
		was := cmp.Or(fd.OldPath, fd.Path)
		if b.old, err = readBlob(ops, c.top, c.from+":"+was, was); err != nil {
			return b, fmt.Errorf("read the old %s: %w", was, err)
		}
	}
	if fd.Status != 'D' {
		if b.new, err = readBlob(ops, c.top, c.tree+":"+fd.Path, fd.Path); err != nil {
			return b, fmt.Errorf("read %s: %w", fd.Path, err)
		}
	}
	return b, nil
}

func readBlob(ops repo.Ops, top, spec, name string) (blobSide, error) {
	out, err := ops.Git(top, nil, "cat-file", "-s", spec)
	if err != nil {
		return blobSide{}, err
	}
	size, err := strconv.ParseInt(out, 10, 64)
	if err != nil {
		return blobSide{}, err
	}
	side := blobSide{there: true, size: size}
	if !showsAsImage(name) || size > widget.MaxImageBytes {
		return side, nil
	}
	data, err := ops.Show(top, spec)
	if err != nil {
		return side, err
	}
	im := &widget.Image{Path: name}
	if im.Load([]byte(data)) == nil {
		side.image = im
	}
	return side, nil
}

func (b blobSides) asImages() bool {
	if !b.old.there && !b.new.there {
		return false
	}
	return (!b.old.there || b.old.image != nil) && (!b.new.there || b.new.image != nil)
}

func (s blobSide) sizeWord() string {
	if !s.there {
		return "none"
	}
	return byteSize(s.size)
}

func (b blobSides) summary() string {
	return fmt.Sprintf("%s. Before: %s. After: %s.", b.kind, b.old.sizeWord(), b.new.sizeWord())
}

func byteSize(n int64) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%d bytes", n)
	case n < 1<<20:
		return strings.Replace(fmt.Sprintf("%.1f KB", float64(n)/(1<<10)), ".0 KB", " KB", 1)
	}
	return strings.Replace(fmt.Sprintf("%.1f MB", float64(n)/(1<<20)), ".0 MB", " MB", 1)
}
