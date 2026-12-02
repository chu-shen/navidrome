package storage

import (
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestApp(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Storage Test Suite")
}

var _ = Describe("Storage", func() {
	When("schema is not registered", func() {
		BeforeEach(func() {
			registry = map[string]constructor{}
		})

		It("should return error", func() {
			_, err := For("file:///tmp")
			Expect(err).To(HaveOccurred())
		})
	})
	When("schema is registered", func() {
		BeforeEach(func() {
			registry = map[string]constructor{}
			Register("file", func(url url.URL) Storage { return &fakeLocalStorage{u: url} })
			Register("s3", func(url url.URL) Storage { return &fakeS3Storage{u: url} })
		})

		It("should return correct implementation", func() {
			s, err := For("file:///tmp")
			Expect(err).ToNot(HaveOccurred())
			Expect(s).To(BeAssignableToTypeOf(&fakeLocalStorage{}))
			Expect(s.(*fakeLocalStorage).u.Scheme).To(Equal("file"))
			Expect(s.(*fakeLocalStorage).u.Path).To(Equal("/tmp"))

			s, err = For("s3:///bucket")
			Expect(err).ToNot(HaveOccurred())
			Expect(s).To(BeAssignableToTypeOf(&fakeS3Storage{}))
			Expect(s.(*fakeS3Storage).u.Scheme).To(Equal("s3"))
			Expect(s.(*fakeS3Storage).u.Path).To(Equal("/bucket"))
		})
		It("should return a file implementation when schema is not specified", func() {
			s, err := For("/tmp")
			Expect(err).ToNot(HaveOccurred())
			Expect(s).To(BeAssignableToTypeOf(&fakeLocalStorage{}))
			Expect(s.(*fakeLocalStorage).u.Scheme).To(Equal("file"))
			Expect(s.(*fakeLocalStorage).u.Path).To(Equal("/tmp"))
		})
		It("should return a file implementation for a relative folder", func() {
			s, err := For("tmp")
			Expect(err).ToNot(HaveOccurred())
			cwd, _ := os.Getwd()
			Expect(s).To(BeAssignableToTypeOf(&fakeLocalStorage{}))
			u := s.(*fakeLocalStorage).u
			Expect(u.Scheme).To(Equal("file"))
			// On Windows the drive letter lands in u.Host, so re-join it with
			// u.Path (as newLocalStorage does) to keep the assertion OS-independent.
			got := filepath.Join(u.Host, filepath.FromSlash(u.Path))
			Expect(got).To(Equal(filepath.Join(cwd, "tmp")))
		})
		It("should return error if schema is unregistered", func() {
			_, err := For("webdav:///tmp")
			Expect(err).To(HaveOccurred())
		})
		DescribeTable("should handle paths with special characters correctly",
			func(inputPath string) {
				s, err := For(inputPath)
				Expect(err).ToNot(HaveOccurred())
				Expect(s).To(BeAssignableToTypeOf(&fakeLocalStorage{}))
				Expect(s.(*fakeLocalStorage).u.Scheme).To(Equal("file"))
				// The path should be exactly the same as the input - after URL parsing it gets decoded back
				Expect(s.(*fakeLocalStorage).u.Path).To(Equal(inputPath))
			},
			Entry("hash symbols", "/tmp/test#folder/file.mp3"),
			Entry("spaces", "/tmp/test folder/file with spaces.mp3"),
			Entry("question marks", "/tmp/test?query/file.mp3"),
			Entry("ampersands", "/tmp/test&amp/file.mp3"),
			Entry("multiple special chars", "/tmp/Song #1 & More?.mp3"),
		)
	})

	Describe("LocalPathToURL", func() {
		It("builds a file:// URL from an absolute path", func() {
			u, err := LocalPathToURL("/tmp/music")
			Expect(err).ToNot(HaveOccurred())
			Expect(u.Scheme).To(Equal("file"))
			Expect(u.Path).To(Equal("/tmp/music"))
		})

		It("escapes special characters and decodes them back in Path", func() {
			u, err := LocalPathToURL("/tmp/Song #1 & More?.mp3")
			Expect(err).ToNot(HaveOccurred())
			Expect(u.Path).To(Equal("/tmp/Song #1 & More?.mp3"))
		})

		It("produces the same url.URL that For uses for a bare path", func() {
			registry = map[string]constructor{}
			Register("file", func(url url.URL) Storage { return &fakeLocalStorage{u: url} })
			s, err := For("/tmp/music")
			Expect(err).ToNot(HaveOccurred())
			direct, err := LocalPathToURL("/tmp/music")
			Expect(err).ToNot(HaveOccurred())
			Expect(s.(*fakeLocalStorage).u).To(Equal(direct))
		})

		// On Windows, library paths are drive-lettered (e.g. C:\Music). This
		// exercises the real conversion to confirm a drive-letter path yields a
		// usable file:// URL on the actual platform (no-op on Unix).
		It("handles a Windows drive-letter path", func() {
			if runtime.GOOS != "windows" {
				Skip("Windows-specific path handling")
			}
			u, err := LocalPathToURL(`C:\Music`)
			Expect(err).ToNot(HaveOccurred())
			Expect(u.Scheme).To(Equal("file"))
		})
	})
})

type fakeLocalStorage struct {
	Storage
	u url.URL
}
type fakeS3Storage struct {
	Storage
	u url.URL
}

var _ = Describe("Archive paths", func() {
	DescribeTable("splits a library path into container and member",
		func(relPath, archive, member string, isMember bool) {
			gotArchive, gotMember, ok := SplitArchivePath(relPath)
			Expect(ok).To(Equal(isMember))
			Expect(gotArchive).To(Equal(archive))
			Expect(gotMember).To(Equal(member))
		},
		Entry("member at the archive root", "a.rar/01.flac", "a.rar", "01.flac", true),
		Entry("member in a directory", "未整理/X.rar/CD/01.flac", "未整理/X.rar", "CD/01.flac", true),
		Entry("zip is a container too", "music/b.zip/x/2.mp3", "music/b.zip", "x/2.mp3", true),
		Entry("the container itself is not a member", "a.rar", "", "", false),
		Entry("plain file", "music/01.flac", "", "", false),
		Entry("archive name only in a directory", "a.rar.dir/01.flac", "", "", false),
	)

	It("tells a member path from a plain one", func() {
		Expect(IsArchivePath("未整理/X.rar/CD/01.flac")).To(BeTrue())
		Expect(IsArchivePath("music/01.flac")).To(BeFalse())
	})
})
