package local

import (
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/navidrome/navidrome/core/storage"
)

// archivePath resolves a library path that leads into an archive. Its components are
// checked in order, so the first regular file with an archive suffix is the container and
// everything after it is the member path. The filesystem guarantees the two can never
// collide: a name is either a file or a directory, never both.
func (lfs *localFS) archivePath(name string) (*archiveIndex, string, bool, error) {
	if !hasArchiveComponent(name) {
		return nil, "", false, nil
	}
	parts := strings.Split(name, "/")
	for i := 1; i <= len(parts); i++ {
		if !storage.IsArchiveName(parts[i-1]) {
			continue
		}
		archive := strings.Join(parts[:i], "/")
		info, err := fs.Stat(lfs.FS, archive)
		if err != nil || info.IsDir() {
			continue
		}
		idx, err := readArchiveIndex(filepath.Join(lfs.root, filepath.FromSlash(archive)))
		if err != nil {
			return nil, "", true, err
		}
		return idx, strings.Join(parts[i:], "/"), true, nil
	}
	return nil, "", false, nil
}

func hasArchiveComponent(name string) bool {
	for part := range strings.SplitSeq(name, "/") {
		if storage.IsArchiveName(part) {
			return true
		}
	}
	return false
}

func (lfs *localFS) Open(name string) (fs.File, error) {
	idx, member, ok, err := lfs.archivePath(name)
	if !ok {
		return lfs.FS.Open(name)
	}
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	if member == "" {
		return idx.openDir(""), nil
	}
	_, isDir, exists := idx.lookup(member)
	if !exists {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	if isDir {
		return idx.openDir(member), nil
	}
	file, err := idx.openMember(member)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	return file, nil
}

func (lfs *localFS) Stat(name string) (fs.FileInfo, error) {
	idx, member, ok, err := lfs.archivePath(name)
	if !ok {
		return fs.Stat(lfs.FS, name)
	}
	if err != nil {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: err}
	}
	if member == "" {
		return archiveFileInfo{name: "", modTime: idx.modTime, dir: true}, nil
	}
	m, isDir, exists := idx.lookup(member)
	if !exists {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrNotExist}
	}
	if isDir {
		return archiveFileInfo{name: member, modTime: idx.modTime, dir: true}, nil
	}
	return archiveFileInfo{name: m.Path, size: m.Size, modTime: m.ModTime}, nil
}


