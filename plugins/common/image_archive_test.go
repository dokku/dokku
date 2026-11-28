package common

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"testing"

	. "github.com/onsi/gomega"
)

type testTarEntry struct {
	name     string
	typeflag byte
	linkname string
	body     []byte
}

type testArchiveImage struct {
	config []byte
	tags   []string
}

func buildTestTar(t *testing.T, entries []testTarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer := tar.NewWriter(&buf)
	for _, entry := range entries {
		typeflag := entry.typeflag
		if typeflag == 0 {
			typeflag = tar.TypeReg
		}
		header := &tar.Header{
			Name:     entry.name,
			Typeflag: typeflag,
			Linkname: entry.linkname,
			Mode:     0644,
			Size:     int64(len(entry.body)),
		}
		if typeflag != tar.TypeReg {
			header.Size = 0
		}
		if err := writer.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if typeflag == tar.TypeReg {
			if _, err := writer.Write(entry.body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func testDigestHex(contents []byte) string {
	sum := sha256.Sum256(contents)
	return hex.EncodeToString(sum[:])
}

func testJSON(t *testing.T, value interface{}) []byte {
	t.Helper()
	contents, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return contents
}

func classicArchiveEntries(t *testing.T, images []testArchiveImage) []testTarEntry {
	t.Helper()
	entries := []testTarEntry{{name: "blobs/", typeflag: tar.TypeDir}, {name: "blobs/sha256/", typeflag: tar.TypeDir}}
	manifest := []map[string]interface{}{}
	for _, image := range images {
		configHex := testDigestHex(image.config)
		entries = append(entries, testTarEntry{name: "blobs/sha256/" + configHex, body: image.config})
		manifest = append(manifest, map[string]interface{}{
			"Config":   "blobs/sha256/" + configHex,
			"RepoTags": image.tags,
			"Layers":   []string{},
		})
	}
	return append(entries, testTarEntry{name: "manifest.json", body: testJSON(t, manifest)})
}

func ociArchiveEntries(t *testing.T, images []testArchiveImage, withManifest bool) []testTarEntry {
	t.Helper()
	entries := []testTarEntry{{name: "blobs/", typeflag: tar.TypeDir}, {name: "blobs/sha256/", typeflag: tar.TypeDir}}
	descriptors := []map[string]interface{}{}
	manifest := []map[string]interface{}{}
	for _, image := range images {
		configHex := testDigestHex(image.config)
		imageManifest := testJSON(t, map[string]interface{}{
			"schemaVersion": 2,
			"mediaType":     "application/vnd.oci.image.manifest.v1+json",
			"config":        map[string]interface{}{"digest": "sha256:" + configHex, "mediaType": "application/vnd.oci.image.config.v1+json"},
			"layers":        []interface{}{},
		})
		manifestHex := testDigestHex(imageManifest)
		entries = append(entries,
			testTarEntry{name: "blobs/sha256/" + configHex, body: image.config},
			testTarEntry{name: "blobs/sha256/" + manifestHex, body: imageManifest},
		)
		for _, tag := range image.tags {
			descriptors = append(descriptors, map[string]interface{}{
				"mediaType":   "application/vnd.oci.image.manifest.v1+json",
				"digest":      "sha256:" + manifestHex,
				"size":        len(imageManifest),
				"annotations": map[string]string{"io.containerd.image.name": tag, "org.opencontainers.image.ref.name": "ignored"},
			})
		}
		manifest = append(manifest, map[string]interface{}{
			"Config":   "blobs/sha256/" + configHex,
			"RepoTags": image.tags,
			"Layers":   []string{},
		})
	}
	entries = append(entries,
		testTarEntry{name: "oci-layout", body: []byte(`{"imageLayoutVersion":"1.0.0"}`)},
		testTarEntry{name: "index.json", body: testJSON(t, map[string]interface{}{"schemaVersion": 2, "manifests": descriptors})},
		testTarEntry{name: "repositories", body: []byte(`{"other":{"latest":"x"}}`)},
	)
	if withManifest {
		entries = append(entries, testTarEntry{name: "manifest.json", body: testJSON(t, manifest)})
	}
	return entries
}

func scanTestArchive(t *testing.T, archive []byte) (*imageArchiveScan, error) {
	t.Helper()
	return scanImageArchive(bytes.NewReader(archive), int64(len(archive)))
}

func rewriteTestArchive(t *testing.T, archive []byte, requested string, tag string) (map[string][]byte, []string, error) {
	t.Helper()
	scan, err := scanTestArchive(t, archive)
	if err != nil {
		return nil, nil, err
	}
	ref, err := NormalizeImageReference(requested)
	if err != nil {
		return nil, nil, err
	}
	selection, err := selectArchiveImage(scan, ref)
	if err != nil {
		return nil, nil, err
	}

	var out bytes.Buffer
	if err := writeRewrittenArchive(&out, bytes.NewReader(archive), int64(len(archive)), scan, selection, tag); err != nil {
		return nil, nil, err
	}

	files := map[string][]byte{}
	names := []string{}
	reader := tar.NewReader(&out)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		contents, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		files[header.Name] = contents
		names = append(names, header.Name)
	}
	return files, names, nil
}

func TestNormalizeImageReference(t *testing.T) {
	RegisterTestingT(t)

	cases := map[string]string{
		"alpine":                       "docker.io/library/alpine:latest",
		"alpine:3.20":                  "docker.io/library/alpine:3.20",
		"library/alpine":               "docker.io/library/alpine:latest",
		"docker.io/alpine:1":           "docker.io/library/alpine:1",
		"dokku/app":                    "docker.io/dokku/app:latest",
		"localhost:5000/a/b:t":         "localhost:5000/a/b:t",
		"registry.example.com/x/y:1.0": "registry.example.com/x/y:1.0",
		"alpine@sha256:" + testDigestHex([]byte("x")): "docker.io/library/alpine@sha256:" + testDigestHex([]byte("x")),
	}
	for input, expected := range cases {
		ref, err := NormalizeImageReference(input)
		Expect(err).NotTo(HaveOccurred(), input)
		Expect(ref.String()).To(Equal(expected), input)
	}

	_, err := NormalizeImageReference("Alpine")
	Expect(err).To(HaveOccurred())

	repository, err := NormalizeImageRepository("dokku/app:5")
	Expect(err).NotTo(HaveOccurred())
	Expect(repository).To(Equal("docker.io/dokku/app"))
}

func TestImageArchiveSelectsOnlyRequestedImage(t *testing.T) {
	RegisterTestingT(t)

	images := []testArchiveImage{
		{config: []byte(`{"a":1}`), tags: []string{"example/a:1"}},
		{config: []byte(`{"b":1}`), tags: []string{"example/b:1", "dokku/other:latest"}},
	}
	tag := ImageArchiveTag("test-app", testDigestHex(images[1].config))
	files, _, err := rewriteTestArchive(t, buildTestTar(t, classicArchiveEntries(t, images)), "example/b:1", tag)
	Expect(err).NotTo(HaveOccurred())

	var manifest []map[string]interface{}
	Expect(json.Unmarshal(files["manifest.json"], &manifest)).To(Succeed())
	Expect(manifest).To(HaveLen(1))
	Expect(manifest[0]["RepoTags"]).To(Equal([]interface{}{tag}))
	Expect(manifest[0]["Config"]).To(Equal("blobs/sha256/" + testDigestHex(images[1].config)))
	Expect(tag).To(Equal("dokku/test-app:load-" + testDigestHex(images[1].config)[:12]))
}

func TestImageArchiveRewritesCombinedArchive(t *testing.T) {
	RegisterTestingT(t)

	images := []testArchiveImage{
		{config: []byte(`{"a":1}`), tags: []string{"docker.io/library/foo:latest", "dokku/other:latest"}},
		{config: []byte(`{"b":1}`), tags: []string{"bar:1"}},
	}
	tag := ImageArchiveTag("test-app", testDigestHex(images[0].config))
	files, _, err := rewriteTestArchive(t, buildTestTar(t, ociArchiveEntries(t, images, true)), "foo", tag)
	Expect(err).NotTo(HaveOccurred())

	Expect(files).NotTo(HaveKey("repositories"))
	Expect(files).To(HaveKey("oci-layout"))

	var manifest []map[string]interface{}
	Expect(json.Unmarshal(files["manifest.json"], &manifest)).To(Succeed())
	Expect(manifest).To(HaveLen(1))
	Expect(manifest[0]["RepoTags"]).To(Equal([]interface{}{tag}))

	var index struct {
		Manifests []struct {
			Annotations map[string]string `json:"annotations"`
		} `json:"manifests"`
	}
	Expect(json.Unmarshal(files["index.json"], &index)).To(Succeed())
	Expect(index.Manifests).To(HaveLen(1))
	Expect(index.Manifests[0].Annotations).To(Equal(map[string]string{
		"io.containerd.image.name":          "docker.io/" + tag,
		"org.opencontainers.image.ref.name": "load-" + testDigestHex(images[0].config)[:12],
	}))
}

func TestImageArchiveIndexOnlyUsesDescriptorDigest(t *testing.T) {
	RegisterTestingT(t)

	images := []testArchiveImage{{config: []byte(`{"a":1}`), tags: []string{"foo:1"}}}
	archive := buildTestTar(t, ociArchiveEntries(t, images, false))
	scan, err := scanTestArchive(t, archive)
	Expect(err).NotTo(HaveOccurred())
	ref, err := NormalizeImageReference("foo:1")
	Expect(err).NotTo(HaveOccurred())
	selection, err := selectArchiveImage(scan, ref)
	Expect(err).NotTo(HaveOccurred())
	Expect(selection.manifestIndex).To(Equal(-1))
	Expect("sha256:" + selection.tagHex).To(Equal(scan.descriptors[0].digest))
}

func TestImageArchiveDigestSelection(t *testing.T) {
	RegisterTestingT(t)

	images := []testArchiveImage{
		{config: []byte(`{"a":1}`), tags: []string{"foo:1"}},
		{config: []byte(`{"b":1}`), tags: []string{"foo:2"}},
	}
	archive := buildTestTar(t, ociArchiveEntries(t, images, true))
	scan, err := scanTestArchive(t, archive)
	Expect(err).NotTo(HaveOccurred())

	byConfig, err := NormalizeImageReference("foo@sha256:" + testDigestHex(images[1].config))
	Expect(err).NotTo(HaveOccurred())
	selection, err := selectArchiveImage(scan, byConfig)
	Expect(err).NotTo(HaveOccurred())
	Expect(selection.tagHex).To(Equal(testDigestHex(images[1].config)))

	byDescriptor, err := NormalizeImageReference("foo@" + scan.descriptors[0].digest)
	Expect(err).NotTo(HaveOccurred())
	selection, err = selectArchiveImage(scan, byDescriptor)
	Expect(err).NotTo(HaveOccurred())
	Expect(selection.tagHex).To(Equal(testDigestHex(images[0].config)))
}

func TestImageArchiveTagOnlyRefName(t *testing.T) {
	RegisterTestingT(t)

	config := []byte(`{"a":1}`)
	configHex := testDigestHex(config)
	imageManifest := testJSON(t, map[string]interface{}{"config": map[string]string{"digest": "sha256:" + configHex}})
	manifestHex := testDigestHex(imageManifest)
	archive := buildTestTar(t, []testTarEntry{
		{name: "blobs/sha256/" + configHex, body: config},
		{name: "blobs/sha256/" + manifestHex, body: imageManifest},
		{name: "index.json", body: testJSON(t, map[string]interface{}{"manifests": []map[string]interface{}{{
			"digest":      "sha256:" + manifestHex,
			"annotations": map[string]string{"org.opencontainers.image.ref.name": "v1"},
		}}})},
	})

	scan, err := scanTestArchive(t, archive)
	Expect(err).NotTo(HaveOccurred())
	ref, err := NormalizeImageReference("anything:v1")
	Expect(err).NotTo(HaveOccurred())
	_, err = selectArchiveImage(scan, ref)
	Expect(err).NotTo(HaveOccurred())
}

func TestImageArchiveSelectionErrors(t *testing.T) {
	RegisterTestingT(t)

	images := []testArchiveImage{
		{config: []byte(`{"a":1}`), tags: []string{"foo:1"}},
		{config: []byte(`{"b":1}`), tags: []string{"docker.io/library/foo:1"}},
	}
	archive := buildTestTar(t, classicArchiveEntries(t, images))

	_, _, err := rewriteTestArchive(t, archive, "missing:1", "dokku/test-app:load-x")
	Expect(err).To(MatchError(ContainSubstring("not found")))

	_, _, err = rewriteTestArchive(t, archive, "foo:1", "dokku/test-app:load-x")
	Expect(err).To(MatchError(ContainSubstring("more than one image")))
}

func TestImageArchiveRejectsInvalidEntries(t *testing.T) {
	RegisterTestingT(t)

	manifest := []byte(`[]`)
	cases := map[string][]testTarEntry{
		"duplicate manifest": {{name: "manifest.json", body: manifest}, {name: "manifest.json", body: manifest}},
		"dot manifest":       {{name: "manifest.json", body: manifest}, {name: "./manifest.json", body: manifest}},
		"dot index":          {{name: "index.json", body: []byte(`{}`)}, {name: "././index.json", body: []byte(`{}`)}},
		"symlink dir alias":  {{name: "x", typeflag: tar.TypeSymlink, linkname: "."}, {name: "x/manifest.json", body: manifest}},
		"symlink to dir":     {{name: "d/", typeflag: tar.TypeDir}, {name: "d/f", body: []byte("x")}, {name: "l", typeflag: tar.TypeSymlink, linkname: "d"}, {name: "manifest.json", body: manifest}},
		"symlink manifest":   {{name: "other", body: manifest}, {name: "manifest.json", typeflag: tar.TypeSymlink, linkname: "other"}},
		"hardlink manifest":  {{name: "manifest.json", body: manifest}, {name: "copy", typeflag: tar.TypeLink, linkname: "manifest.json"}},
		"manifest dir":       {{name: "manifest.json/", typeflag: tar.TypeDir}},
		"absolute path":      {{name: "/etc/passwd", body: []byte("x")}, {name: "manifest.json", body: manifest}},
		"parent path":        {{name: "../x", body: []byte("x")}, {name: "manifest.json", body: manifest}},
		"repositories only":  {{name: "repositories", body: []byte(`{}`)}},
		"missing link":       {{name: "l", typeflag: tar.TypeSymlink, linkname: "nope"}, {name: "manifest.json", body: manifest}},
	}

	for name, entries := range cases {
		_, err := scanTestArchive(t, buildTestTar(t, entries))
		Expect(err).To(HaveOccurred(), name)
	}
}

func TestImageArchiveAcceptsLayerSymlinks(t *testing.T) {
	RegisterTestingT(t)

	config := []byte(`{"a":1}`)
	configHex := testDigestHex(config)
	archive := buildTestTar(t, []testTarEntry{
		{name: "aaa/", typeflag: tar.TypeDir},
		{name: "aaa/layer.tar", body: []byte("layer")},
		{name: "bbb/", typeflag: tar.TypeDir},
		{name: "bbb/layer.tar", typeflag: tar.TypeSymlink, linkname: "../aaa/layer.tar"},
		{name: configHex + ".json", body: config},
		{name: "manifest.json", body: testJSON(t, []map[string]interface{}{{"Config": configHex + ".json", "RepoTags": []string{"foo:1"}, "Layers": []string{"aaa/layer.tar", "bbb/layer.tar"}}})},
	})

	files, names, err := rewriteTestArchive(t, archive, "foo:1", ImageArchiveTag("test-app", configHex))
	Expect(err).NotTo(HaveOccurred())
	Expect(files["aaa/layer.tar"]).To(Equal([]byte("layer")))
	Expect(files[configHex+".json"]).To(Equal(config))
	Expect(names).To(ContainElement("bbb/layer.tar"))
}

func TestVerifyLoadedImageNames(t *testing.T) {
	RegisterTestingT(t)

	Expect(verifyLoadedImageNames("Loaded image: dokku/test-app:load-abc\n", "dokku/test-app:load-abc")).To(Succeed())
	Expect(verifyLoadedImageNames("Loaded image: dokku/test-app:load-abc\nLoaded image: dokku/other:latest\n", "dokku/test-app:load-abc")).NotTo(Succeed())
}

func TestResolveParallelCount(t *testing.T) {
	RegisterTestingT(t)

	count, err := ResolveParallelCount(-1)
	Expect(err).NotTo(HaveOccurred())
	Expect(count).To(BeNumerically(">", 0))

	count, err = ResolveParallelCount(4)
	Expect(err).NotTo(HaveOccurred())
	Expect(count).To(Equal(4))

	_, err = ResolveParallelCount(-2)
	Expect(err).To(HaveOccurred())
}
