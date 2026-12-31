package app

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"io"
	"os"
	"runtime"
	"strings"
)

const managerLicenseLimit = 1 << 20

var badManagerArchive = errors.New("管理器更新包的文件、类型或大小不符合发布格式")

type managerReader struct {
	ctx context.Context
	r   io.Reader
}

func (r managerReader) Read(p []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.r.Read(p)
}

func stageManager(ctx context.Context, archivePath, expectedHash, destination string) error {
	return stageManagerFor(ctx, runtime.GOOS, archivePath, expectedHash, destination)
}

func stageManagerFor(ctx context.Context, platform, archivePath, expectedHash, destination string) (err error) {
	if e := ctx.Err(); e != nil {
		return e
	}
	st, e := os.Lstat(archivePath)
	if e != nil {
		return e
	}
	if !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > limit {
		return badManagerArchive
	}
	// Hash and unpack the same bounded snapshot, even if the cache changes in place.
	f, e := os.Open(archivePath)
	if e != nil {
		return e
	}
	data := make([]byte, st.Size()+1)
	n, e := io.ReadFull(managerReader{ctx, f}, data)
	f.Close()
	if e != nil && e != io.ErrUnexpectedEOF {
		return e
	}
	data = data[:n]
	if int64(n) != st.Size() || !strings.EqualFold(storage.Digest(data), expectedHash) {
		return badHash
	}
	out, e := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if e != nil {
		return e
	}
	defer func() {
		if e := out.Close(); err == nil {
			err = e
		}
		if err != nil {
			os.Remove(destination)
		}
	}()
	pack := managerPackage{ctx: ctx, out: out}
	switch platform {
	case "windows":
		e = pack.unzip(data)
	case "linux":
		e = pack.untar(data)
	default:
		return badManagerArchive
	}
	if e != nil {
		return e
	}
	if !pack.program || !pack.license {
		return badManagerArchive
	}
	if e = out.Sync(); e != nil {
		return e
	}
	return ctx.Err()
}

type managerPackage struct {
	ctx              context.Context
	out              io.Writer
	program, license bool
}

func (p *managerPackage) copyEntry(name, program, license string, size int64, r io.Reader) error {
	var dst io.Writer
	switch {
	case name == program && !p.program && size > 0 && size <= limit:
		p.program = true
		dst = p.out
	case name == license && !p.license && size > 0 && size <= managerLicenseLimit:
		p.license = true
		dst = io.Discard
	default:
		return badManagerArchive
	}
	// Read through EOF to check ZIP CRCs, including the discarded license.
	n, e := io.Copy(dst, io.LimitReader(managerReader{p.ctx, r}, size+1))
	if e != nil {
		return e
	}
	if n != size {
		return badManagerArchive
	}
	return nil
}

func (p *managerPackage) unzip(data []byte) error {
	z, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil {
		return e
	}
	if len(z.File) != 2 {
		return badManagerArchive
	}
	for _, f := range z.File {
		if !f.Mode().IsRegular() || f.Flags&1 != 0 {
			return badManagerArchive
		}
		r, e := f.Open()
		if e != nil {
			return e
		}
		e = p.copyEntry(f.Name, platform.Manager+".exe", "LICENSE", int64(f.UncompressedSize64), r)
		r.Close()
		if e != nil {
			return e
		}
	}
	return nil
}

func (p *managerPackage) untar(data []byte) error {
	const program = platform.Manager + "/" + platform.Manager
	src := bytes.NewReader(data)
	gz, e := gzip.NewReader(src)
	if e != nil {
		return e
	}
	defer gz.Close()
	gz.Multistream(false)
	// Bound the whole stream, including metadata consumed internally by archive/tar.
	stream := &io.LimitedReader{R: managerReader{p.ctx, gz}, N: limit + managerLicenseLimit + 64<<10}
	tr := tar.NewReader(stream)
	for {
		h, e := tr.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return e
		}
		if h.Typeflag != tar.TypeReg || h.Linkname != "" || h.Name == program && h.Mode&0100 == 0 {
			return badManagerArchive
		}
		if e = p.copyEntry(h.Name, program, platform.Manager+"/LICENSE", h.Size, tr); e != nil {
			return e
		}
	}
	// GNU tar pads its final record with zeros. Consume it to verify the gzip trailer.
	padding, e := readLimit(stream, 10<<10)
	if e != nil {
		return e
	}
	if stream.N == 0 || src.Len() != 0 || len(bytes.Trim(padding, "\x00")) != 0 {
		return badManagerArchive
	}
	return nil
}
