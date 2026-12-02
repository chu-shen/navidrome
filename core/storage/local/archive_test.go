package local

import (
	"archive/zip"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/navidrome/navidrome/core/storage"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func writeTestZip(path string, files map[string]string) {
	GinkgoHelper()
	f, err := os.Create(path)
	Expect(err).NotTo(HaveOccurred())
	defer f.Close()
	zw := zip.NewWriter(f)
	for name, content := range files {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Modified: time.Unix(1700000000, 0)})
		Expect(err).NotTo(HaveOccurred())
		_, err = io.WriteString(w, content)
		Expect(err).NotTo(HaveOccurred())
	}
	Expect(zw.Close()).To(Succeed())
}

var _ = Describe("archive", func() {
	It("recognises the supported container formats", func() {
		Expect(storage.IsArchiveName("album.zip")).To(BeTrue())
		Expect(storage.IsArchiveName("album.RAR")).To(BeTrue())
		Expect(storage.IsArchiveName("album.7z")).To(BeFalse())
		Expect(storage.IsArchiveName("album.flac")).To(BeFalse())
	})

	It("lists a zip as a directory tree and reads its members", func() {
		dir := GinkgoT().TempDir()
		path := filepath.Join(dir, "album.zip")
		writeTestZip(path, map[string]string{
			"CD/01.flac": "hello world",
			"CD/02.flac": "second track",
			"cover.jpg":  "img",
		})

		idx, err := readArchiveIndex(path)
		Expect(err).NotTo(HaveOccurred())

		root, err := idx.openDir("").ReadDir(-1)
		Expect(err).NotTo(HaveOccurred())
		Expect(root).To(HaveLen(2))
		Expect(root[0].Name()).To(Equal("CD"))
		Expect(root[0].IsDir()).To(BeTrue())
		Expect(root[1].Name()).To(Equal("cover.jpg"))
		Expect(root[1].IsDir()).To(BeFalse())

		// Directories are derived from member paths, without stored directory entries.
		cd, err := idx.openDir("CD").ReadDir(-1)
		Expect(err).NotTo(HaveOccurred())
		Expect(cd).To(HaveLen(2))
		Expect(cd[0].Name()).To(Equal("01.flac"))
		Expect(cd[0].Info()).ToNot(BeNil())
		size, err := cd[0].Info()
		Expect(err).NotTo(HaveOccurred())
		Expect(size.Size()).To(Equal(int64(len("hello world"))))

		member, err := idx.openMember("CD/01.flac")
		Expect(err).NotTo(HaveOccurred())
		defer member.Close()
		info, err := member.Stat()
		Expect(err).NotTo(HaveOccurred())
		Expect(info.ModTime().UTC()).To(Equal(time.Unix(1700000000, 0).UTC()))
		Expect(info.(interface{ BirthTime() time.Time }).BirthTime()).To(Equal(info.ModTime()))

		data, err := io.ReadAll(member)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(data)).To(Equal("hello world"))
	})

	It("seeks inside a compressed member and re-reads it from the start", func() {
		dir := GinkgoT().TempDir()
		path := filepath.Join(dir, "album.zip")
		writeTestZip(path, map[string]string{"CD/01.flac": "hello world"})

		idx, err := readArchiveIndex(path)
		Expect(err).NotTo(HaveOccurred())
		member, err := idx.openMember("CD/01.flac")
		Expect(err).NotTo(HaveOccurred())
		defer member.Close()

		Expect(member.Seek(6, io.SeekStart)).To(Equal(int64(6)))
		rest, err := io.ReadAll(member)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(rest)).To(Equal("world"))

		// A backwards seek restarts the decoder: the end of the member reports its size.
		Expect(member.Seek(0, io.SeekEnd)).To(Equal(int64(len("hello world"))))
		Expect(member.Seek(0, io.SeekStart)).To(Equal(int64(0)))
		whole, err := io.ReadAll(member)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(whole)).To(Equal("hello world"))

		buf := make([]byte, 5)
		n, err := member.ReadAt(buf, 6)
		Expect(err).NotTo(HaveOccurred())
		Expect(n).To(Equal(5))
		Expect(string(buf)).To(Equal("world"))
	})

	It("reports a missing member and refuses to open a directory as a file", func() {
		dir := GinkgoT().TempDir()
		path := filepath.Join(dir, "album.zip")
		writeTestZip(path, map[string]string{"CD/01.flac": "x"})

		idx, err := readArchiveIndex(path)
		Expect(err).NotTo(HaveOccurred())
		_, err = idx.openMember("CD/nope.flac")
		Expect(err).To(MatchError(ContainSubstring("file does not exist")))
		_, err = idx.openMember("CD")
		Expect(err).To(HaveOccurred())
	})

	It("presents an archive as a directory tree through the library filesystem", func() {
		root := GinkgoT().TempDir()
		Expect(os.MkdirAll(filepath.Join(root, "music"), 0o755)).To(Succeed())
		writeTestZip(filepath.Join(root, "music", "album.zip"), map[string]string{
			"CD/01.flac": "hello",
			"cover.jpg":  "img",
		})
		lfs := &localFS{FS: os.DirFS(root), root: root}

		var walked []string
		Expect(fs.WalkDir(lfs, "music/album.zip", func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			walked = append(walked, p)
			return nil
		})).To(Succeed())
		Expect(walked).To(Equal([]string{
			"music/album.zip",
			"music/album.zip/CD",
			"music/album.zip/CD/01.flac",
			"music/album.zip/cover.jpg",
		}))

		info, err := fs.Stat(lfs, "music/album.zip")
		Expect(err).NotTo(HaveOccurred())
		Expect(info.IsDir()).To(BeTrue())

		info, err = fs.Stat(lfs, "music/album.zip/CD/01.flac")
		Expect(err).NotTo(HaveOccurred())
		Expect(info.Size()).To(Equal(int64(len("hello"))))

		// The real file still opens normally when a path does not lead into an archive.
		Expect(os.WriteFile(filepath.Join(root, "music", "plain.flac"), []byte("x"), 0o644)).To(Succeed())
		plain, err := lfs.Open("music/plain.flac")
		Expect(err).NotTo(HaveOccurred())
		Expect(plain.Close()).To(Succeed())
	})
})


