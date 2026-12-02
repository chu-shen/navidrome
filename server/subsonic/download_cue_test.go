package subsonic

import (
	"context"
	"io"
	"mime"
	"net/http/httptest"
	"os"
	"path/filepath"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/core"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

type cueDownloadArchiver struct {
	core.Archiver
	format string
}

func (a *cueDownloadArchiver) ZipAlbum(_ context.Context, _ string, format string, _ int, w io.Writer) error {
	a.format = format
	_, err := io.WriteString(w, "converted album archive")
	return err
}

type cueDownloadArtists struct{ model.ArtistRepository }

func (cueDownloadArtists) Get(context.Context, string) (*model.Artist, error) {
	return nil, model.ErrNotFound
}

type cueDownloadPlaylists struct{ model.PlaylistRepository }

func (cueDownloadPlaylists) Get(context.Context, string) (*model.Playlist, error) {
	return nil, model.ErrNotFound
}

type cueDownloadRadios struct{ model.RadioRepository }

func (cueDownloadRadios) Get(context.Context, string) (*model.Radio, error) {
	return nil, model.ErrNotFound
}

type cueDownloadAlbums struct {
	model.AlbumRepository
	albums model.Albums
}

func (r cueDownloadAlbums) Get(_ context.Context, id string) (*model.Album, error) {
	for i := range r.albums {
		if r.albums[i].ID == id {
			return &r.albums[i], nil
		}
	}
	return nil, model.ErrNotFound
}

type cueDownloadMediaFiles struct {
	model.MediaFileRepository
	files   model.MediaFiles
	options model.QueryOptions
}

func (r *cueDownloadMediaFiles) Get(_ context.Context, id string) (*model.MediaFile, error) {
	for i := range r.files {
		if r.files[i].ID == id {
			return &r.files[i], nil
		}
	}
	return nil, model.ErrNotFound
}

func (r *cueDownloadMediaFiles) GetAll(_ context.Context, options ...model.QueryOptions) (model.MediaFiles, error) {
	if len(options) > 0 {
		r.options = options[0]
	}
	return r.files, nil
}

// cueDownloadDS serves only the repository lookups a download resolves the entity with.
type cueDownloadDS struct {
	model.DataStore
	mediaFiles *cueDownloadMediaFiles
	albums     cueDownloadAlbums
}

func (d cueDownloadDS) Artist() model.ArtistRepository       { return cueDownloadArtists{} }
func (d cueDownloadDS) Album() model.AlbumRepository         { return d.albums }
func (d cueDownloadDS) Playlist() model.PlaylistRepository   { return cueDownloadPlaylists{} }
func (d cueDownloadDS) MediaFile() model.MediaFileRepository { return d.mediaFiles }
func (d cueDownloadDS) Radio() model.RadioRepository         { return cueDownloadRadios{} }

var _ = Describe("CUE original downloads", func() {
	DescribeTable("distinguishes original files from converted tracks", func(id, format string, original bool) {
		conf.Update(func(c *conf.Options) {
			c.EnableDownloads = true
			c.AutoTranscodeDownload = false
		})
		name := filepath.Join(GinkgoT().TempDir(), "original album.flac")
		source := []byte("fLaC unchanged complete album image")
		Expect(os.WriteFile(name, source, 0600)).To(Succeed())
		repo := &cueDownloadMediaFiles{files: model.MediaFiles{
			{ID: "track1", AlbumID: "album", Path: filepath.Base(name), LibraryPath: filepath.Dir(name), CueTrack: 1},
			{ID: "track2", AlbumID: "album", Path: filepath.Base(name), LibraryPath: filepath.Dir(name), CueTrack: 2},
		}}
		ds := cueDownloadDS{mediaFiles: repo, albums: cueDownloadAlbums{albums: model.Albums{{ID: "album", Name: "Album"}}}}
		archiver := &cueDownloadArchiver{}
		router := &Router{ds: ds, archiver: archiver}
		w := httptest.NewRecorder()
		_, err := router.Download(w, newGetRequest("id="+id+"&format="+format))
		Expect(err).NotTo(HaveOccurred())
		if original {
			Expect(w.Body.Bytes()).To(Equal(source))
			_, params, err := mime.ParseMediaType(w.Header().Get("Content-Disposition"))
			Expect(err).NotTo(HaveOccurred())
			Expect(params["filename"]).To(Equal("original album.flac"))
			Expect(archiver.format).To(BeEmpty())
			if id == "album" {
				Expect(repo.options.Filters).To(Equal(sqlb.Eq{"album_id": "album", "missing": false}))
			}
		} else {
			Expect(archiver.format).To(Equal("flac"))
			Expect(w.Header().Get("Content-Type")).To(Equal("application/zip"))
		}
	}, Entry("original album", "album", "raw", true), Entry("default album", "album", "", true), Entry("original track", "track1", "raw", true), Entry("converted FLAC album", "album", "flac", false))

	It("keeps mixed and multi-image albums as archives", func() {
		Expect(singleCUESource(nil)).To(BeNil())
		Expect(singleCUESource(model.MediaFiles{{Path: "one.flac", CueTrack: 1}, {Path: "two.flac", CueTrack: 2}})).To(BeNil())
		Expect(singleCUESource(model.MediaFiles{{Path: "one.flac", CueTrack: 1}, {Path: "one.flac"}})).To(BeNil())
	})
})
