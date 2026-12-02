package local

import (
	"archive/zip"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwaples/rardecode/v2"
)

// archiveSuffixes are the container formats read as folders. Anything else stays an opaque file.
var archiveSuffixes = []string{".zip", ".rar"}

// IsArchiveName reports whether a file name has a suffix the scanner can read as a folder.
func IsArchiveName(name string) bool {
	for _, suffix := range archiveSuffixes {
		if strings.EqualFold(path.Ext(name), suffix) {
			return true
		}
	}
	return false
}

// archiveMember is one entry of an archive's index.
type archiveMember struct {
	Path    string // slash-separated path inside the archive
	Size    int64  // uncompressed size
	ModTime time.Time
	IsDir   bool
}

// archiveIndex is the member list of one archive, read from its directory headers.
// It never holds file contents, so listing a large archive costs a few seeks.
type archiveIndex struct {
	path    string
	modTime time.Time
	solid   bool
	members []archiveMember
}

func (idx *archiveIndex) isZip() bool {
	return strings.EqualFold(path.Ext(idx.path), ".zip")
}

// archiveFileInfo describes a virtual directory or an archive member.
type archiveFileInfo struct {
	name    string
	size    int64
	modTime time.Time
	dir     bool
}

func (i archiveFileInfo) Name() string       { return path.Base(i.name) }
func (i archiveFileInfo) Size() int64        { return i.size }
func (i archiveFileInfo) ModTime() time.Time { return i.modTime }
func (i archiveFileInfo) IsDir() bool        { return i.dir }
func (i archiveFileInfo) Sys() any           { return nil }

func (i archiveFileInfo) Mode() fs.FileMode {
	if i.dir {
		return fs.ModeDir | 0o555
	}
	return 0o444
}

// BirthTime takes the archive's timestamp: the real one is unknown for a member, and a
// value that changes between scans would keep the track's "recently added" date moving.
func (i archiveFileInfo) BirthTime() time.Time { return i.modTime }

func (i archiveFileInfo) dirEntry() fs.DirEntry { return archiveDirEntry{i} }

type archiveDirEntry struct{ info archiveFileInfo }

func (e archiveDirEntry) Name() string               { return e.info.Name() }
func (e archiveDirEntry) IsDir() bool                { return e.info.IsDir() }
func (e archiveDirEntry) Type() fs.FileMode          { return e.info.Mode().Type() }
func (e archiveDirEntry) Info() (fs.FileInfo, error) { return e.info, nil }

// archiveDir is the virtual directory at an archive path: the archive root itself (""),
// or one of the directories inside it.
type archiveDir struct {
	index   *archiveIndex
	dir     string
	info    archiveFileInfo
	entries []fs.DirEntry
	read    int
}

func (d *archiveDir) Stat() (fs.FileInfo, error) { return d.info, nil }
func (d *archiveDir) Close() error               { return nil }

func (d *archiveDir) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: d.dir, Err: fs.ErrInvalid}
}

// ReadDir lists the direct children. Directories are derived from member paths, so an
// archive that stores no explicit directory entries still lists its tree.
func (d *archiveDir) ReadDir(n int) ([]fs.DirEntry, error) {
	if d.entries == nil {
		d.entries = d.index.childEntries(d.dir)
	}
	rest := d.entries[d.read:]
	if n <= 0 || n >= len(rest) {
		d.read = len(d.entries)
		return rest, nil
	}
	d.read += n
	return rest[:n], nil
}

// memberFile reads one archive member. It is an io.ReadSeeker and an io.ReaderAt because
// the metadata reader and the CUE WAV parser both need random access.
type memberFile struct {
	index *archiveIndex
	name  string
	size  int64
	info  archiveFileInfo
	mu    sync.Mutex
	cur   io.ReadCloser
	pos   int64
}

func (f *memberFile) Stat() (fs.FileInfo, error) { return f.info, nil }

func (f *memberFile) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closeCurrent()
}

func (f *memberFile) closeCurrent() error {
	if f.cur == nil {
		return nil
	}
	err := f.cur.Close()
	f.cur = nil
	return err
}

func (f *memberFile) Read(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cur == nil {
		cur, err := f.index.openMemberAt(f.name, f.pos)
		if err != nil {
			return 0, err
		}
		f.cur = cur
	}
	n, err := f.cur.Read(p)
	f.pos += int64(n)
	return n, err
}

func (f *memberFile) Seek(offset int64, whence int) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	target, err := f.target(offset, whence)
	if err != nil {
		return 0, err
	}
	if target == f.pos {
		return target, nil
	}
	return f.seekLocked(target)
}

// ReadAt reads at off, moving the stream: an archive member has one decoder, and keeping
// a second one alive to preserve the offset would double the work for sequential reads.
func (f *memberFile) ReadAt(p []byte, off int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := f.seekLocked(off); err != nil {
		return 0, err
	}
	var read int
	for read < len(p) {
		if f.cur == nil {
			cur, err := f.index.openMemberAt(f.name, f.pos)
			if err != nil {
				return read, err
			}
			f.cur = cur
		}
		n, err := f.cur.Read(p[read:])
		f.pos += int64(n)
		read += n
		if errors.Is(err, io.EOF) {
			return read, io.EOF
		}
		if err != nil {
			return read, err
		}
	}
	return read, nil
}

func (f *memberFile) seekLocked(target int64) (int64, error) {
	// Seeks that only move forward are cheaper as discards than as a decoder restart.
	if f.cur != nil && target > f.pos && target-f.pos <= maxDiscardSeek {
		if _, err := io.CopyN(io.Discard, f.cur, target-f.pos); err != nil {
			return 0, err
		}
		f.pos = target
		return target, nil
	}
	if err := f.closeCurrent(); err != nil {
		return 0, err
	}
	f.pos = target
	return target, nil
}

func (f *memberFile) target(offset int64, whence int) (int64, error) {
	var target int64
	switch whence {
	case io.SeekStart:
		target = offset
	case io.SeekCurrent:
		target = f.pos + offset
	case io.SeekEnd:
		target = f.size + offset
	default:
		return 0, errors.New("archive: invalid seek whence")
	}
	if target < 0 {
		return 0, errors.New("archive: negative seek position")
	}
	return target, nil
}

// maxDiscardSeek bounds how much compressed data a seek may throw away before it is
// cheaper to restart the decoder.
const maxDiscardSeek = 8 << 20

// skipReader discards the first offset bytes of an opened member, so the caller sees its
// contents from offset on. Both the member reader and the archive handle stay open.
type skipReader struct {
	io.Reader
	closers []io.Closer
}

func (s *skipReader) Close() error {
	var err error
	for _, c := range s.closers {
		err = errors.Join(err, c.Close())
	}
	return err
}

func skip(rc io.Reader, offset int64) error {
	if offset <= 0 {
		return nil
	}
	_, err := io.CopyN(io.Discard, rc, offset)
	return err
}

func (idx *archiveIndex) childEntries(dir string) []fs.DirEntry {
	var entries []fs.DirEntry
	seen := make(map[string]bool, len(idx.members))
	for _, m := range idx.members {
		rel := m.Path
		if dir != "" {
			prefix := dir + "/"
			if !strings.HasPrefix(rel, prefix) {
				continue
			}
			rel = rel[len(prefix):]
		}
		if rel == "" {
			continue
		}
		// A member deeper down implies the directory that holds it.
		if i := strings.IndexByte(rel, '/'); i >= 0 {
			name := rel[:i]
			if seen[name] {
				continue
			}
			seen[name] = true
			entries = append(entries, archiveFileInfo{
				name: path.Join(dir, name), modTime: idx.modTime, dir: true,
			}.dirEntry())
			continue
		}
		if m.IsDir {
			// Explicit directory entries carry no size or content.
			if seen[rel] {
				continue
			}
			seen[rel] = true
			entries = append(entries, archiveFileInfo{
				name: path.Join(dir, rel), modTime: m.ModTime, dir: true,
			}.dirEntry())
			continue
		}
		seen[rel] = true
		entries = append(entries, archiveFileInfo{
			name:    path.Join(dir, rel),
			size:    m.Size,
			modTime: m.ModTime,
		}.dirEntry())
	}
	// os.DirFS returns sorted names, and the scanner relies on a stable order.
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries
}

// lookup finds the member at name, and reports whether it is a directory. A path that is
// not stored explicitly is a directory when some member lives below it.
func (idx *archiveIndex) lookup(name string) (archiveMember, bool, bool) {
	for _, m := range idx.members {
		if m.Path != name {
			continue
		}
		if m.IsDir {
			return m, true, true
		}
		return m, false, true
	}
	prefix := name + "/"
	for _, m := range idx.members {
		if strings.HasPrefix(m.Path, prefix) {
			return archiveMember{Path: name, ModTime: idx.modTime, IsDir: true}, true, true
		}
	}
	return archiveMember{}, false, false
}

func (idx *archiveIndex) openDir(name string) *archiveDir {
	return &archiveDir{index: idx, dir: name, info: archiveFileInfo{
		name: name, modTime: idx.modTime, dir: true,
	}}
}

func (idx *archiveIndex) openMember(name string) (*memberFile, error) {
	m, isDir, ok := idx.lookup(name)
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	if isDir {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	return &memberFile{
		index: idx,
		name:  m.Path,
		size:  m.Size,
		info:  archiveFileInfo{name: m.Path, size: m.Size, modTime: m.ModTime},
	}, nil
}

// openMemberAt opens a decoder positioned at offset. There is no way to start a compressed
// stream in the middle, so the bytes before offset are decoded and dropped.
func (idx *archiveIndex) openMemberAt(name string, offset int64) (io.ReadCloser, error) {
	if idx.isZip() {
		return idx.openZipMember(name, offset)
	}
	return idx.openRarMember(name, offset)
}

func (idx *archiveIndex) openZipMember(name string, offset int64) (io.ReadCloser, error) {
	zr, err := zip.OpenReader(idx.path)
	if err != nil {
		return nil, err
	}
	for _, f := range zr.File {
		if strings.TrimSuffix(f.Name, "/") != name {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			_ = zr.Close()
			return nil, err
		}
		sr := &skipReader{Reader: rc, closers: []io.Closer{rc, zr}}
		if err := skip(sr, offset); err != nil {
			_ = sr.Close()
			return nil, err
		}
		return sr, nil
	}
	_ = zr.Close()
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}

func (idx *archiveIndex) openRarMember(name string, offset int64) (io.ReadCloser, error) {
	r, err := rardecode.OpenReader(idx.path)
	if err != nil {
		return nil, err
	}
	for {
		header, err := r.Next()
		if errors.Is(err, io.EOF) {
			_ = r.Close()
			return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
		}
		if err != nil {
			_ = r.Close()
			return nil, err
		}
		if rarMemberPath(header.Name) != name {
			continue
		}
		sr := &skipReader{Reader: r, closers: []io.Closer{r}}
		if err := skip(sr, offset); err != nil {
			_ = sr.Close()
			return nil, err
		}
		return sr, nil
	}
}

func rarMemberPath(name string) string {
	return strings.ReplaceAll(strings.TrimSuffix(name, "/"), "\\", "/")
}

// readArchiveIndex parses an archive's directory. The result is cached until the archive's
// size or timestamp changes, so listing a library does not re-read every header twice.
func readArchiveIndex(absPath string) (*archiveIndex, error) {
	info, err := os.Stat(absPath)
	if err != nil {
		return nil, err
	}
	key := absPath + "\x00" + info.ModTime().UTC().Format(time.RFC3339Nano) + "\x00" + strconv.FormatInt(info.Size(), 10)
	if cached, ok := archiveIndexes.get(key); ok {
		return cached, nil
	}
	idx := &archiveIndex{path: absPath, modTime: info.ModTime()}
	if idx.isZip() {
		err = idx.readZip()
	} else {
		err = idx.readRar()
	}
	if err != nil {
		return nil, err
	}
	archiveIndexes.put(key, idx)
	return idx, nil
}

// indexCache keeps the parsed indexes of recently seen archives. Rewritten archives leave
// their old key behind, so the map is dropped wholesale once it grows past a scan's worth.
type indexCache struct {
	mu sync.Mutex
	m  map[string]*archiveIndex
}

const maxCachedIndexes = 4096

func (c *indexCache) get(key string) (*archiveIndex, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	idx, ok := c.m[key]
	return idx, ok
}

func (c *indexCache) put(key string, idx *archiveIndex) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.m) >= maxCachedIndexes {
		c.m = make(map[string]*archiveIndex, maxCachedIndexes)
	}
	c.m[key] = idx
}

var archiveIndexes = &indexCache{m: map[string]*archiveIndex{}}

func (idx *archiveIndex) readZip() error {
	zr, err := zip.OpenReader(idx.path)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, f := range zr.File {
		name := strings.TrimSuffix(f.Name, "/")
		if name == "" {
			continue
		}
		if f.Flags&0x1 != 0 {
			return errors.New("archive " + idx.path + ": encrypted entries are not supported")
		}
		idx.members = append(idx.members, archiveMember{
			Path:    name,
			Size:    int64(f.UncompressedSize64),
			ModTime: f.Modified,
			IsDir:   strings.HasSuffix(f.Name, "/"),
		})
	}
	return nil
}

func (idx *archiveIndex) readRar() error {
	r, err := rardecode.OpenReader(idx.path)
	if err != nil {
		return err
	}
	defer r.Close()
	for {
		header, err := r.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := rarMemberPath(header.Name)
		if name == "" {
			continue
		}
		idx.solid = idx.solid || header.Solid
		if header.Encrypted {
			return errors.New("archive " + idx.path + ": encrypted entries are not supported")
		}
		idx.members = append(idx.members, archiveMember{
			Path:    name,
			Size:    header.UnPackedSize,
			ModTime: header.ModificationTime,
			IsDir:   header.IsDir,
		})
	}
}
