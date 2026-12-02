package storage

import (
	"fmt"
	"io"
	"io/fs"
)

// File is a media file opened for reading. It is seekable because every consumer needs
// random access — range requests, tag reading and the CUE WAV parser all seek — and it can
// report its size and modification time without a separate lookup.
type File interface {
	io.ReadSeekCloser
	Stat() (fs.FileInfo, error)
}

// OpenFile opens a library-relative path for reading, through the storage backend the
// library is configured with. Archive members are read through the same call.
func OpenFile(libPath, relPath string) (File, error) {
	s, err := For(libPath)
	if err != nil {
		return nil, err
	}
	fsys, err := s.FS()
	if err != nil {
		return nil, err
	}
	f, err := fsys.Open(relPath)
	if err != nil {
		return nil, err
	}
	file, ok := f.(File)
	if !ok {
		_ = f.Close()
		return nil, fmt.Errorf("open %s: %w", relPath, fs.ErrInvalid)
	}
	return file, nil
}
