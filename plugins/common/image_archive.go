package common

import (
	"archive/tar"
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	imageArchiveManifestFile     = "manifest.json"
	imageArchiveIndexFile        = "index.json"
	imageArchiveLayoutFile       = "oci-layout"
	imageArchiveRepositoriesFile = "repositories"

	imageArchiveMaxMetadataSize = 16 << 20
	imageArchiveMaxBlobSize     = 4 << 20

	imageArchiveContainerdNameAnnotation = "io.containerd.image.name"
	imageArchiveOCIRefNameAnnotation     = "org.opencontainers.image.ref.name"
)

var (
	imageArchiveMetadataFiles = map[string]bool{
		imageArchiveManifestFile:     true,
		imageArchiveIndexFile:        true,
		imageArchiveLayoutFile:       true,
		imageArchiveRepositoriesFile: true,
	}
	imageArchiveDigestPattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
	imageArchiveHexPattern    = regexp.MustCompile(`^[a-f0-9]{64}$`)
	imageArchiveLoadedPattern = regexp.MustCompile(`^Loaded image: (.+)$`)
)

// ImageArchiveRetagInput is the input for the ImageArchiveRetag function
type ImageArchiveRetagInput struct {
	// AppName is the name of the app the image is loaded for
	AppName string

	// RequestedImage is the image reference used to select an image in the archive
	RequestedImage string

	// Archive is the image archive, as produced by docker image save
	Archive io.Reader
}

// ImageArchiveRetagResult is the result of the ImageArchiveRetag function
type ImageArchiveRetagResult struct {
	// Tag is the name the selected image was loaded as
	Tag string
}

// imageArchiveManifestEntry is a single entry in a docker image archive manifest.json
type imageArchiveManifestEntry struct {
	fields       map[string]json.RawMessage
	configDigest string
	repoTags     []string
}

// imageArchiveDescriptor is a top-level descriptor in an oci index.json
type imageArchiveDescriptor struct {
	fields      map[string]json.RawMessage
	digest      string
	mediaType   string
	annotations map[string]string
	configs     []string
}

// imageArchiveScan holds the validated metadata of an image archive
type imageArchiveScan struct {
	metadata        map[string][]byte
	metadataModTime map[string]time.Time
	manifest        []imageArchiveManifestEntry
	indexFields     map[string]json.RawMessage
	descriptors     []imageArchiveDescriptor
}

// imageArchiveSelection is the image selected from an image archive
type imageArchiveSelection struct {
	manifestIndex   int
	descriptorIndex int
	tagHex          string
}

// ImageArchiveTag returns the name an image is loaded as for a given app
func ImageArchiveTag(appName string, digestHex string) string {
	return fmt.Sprintf("%s:load-%s", GetAppImageRepo(appName), digestHex[:12])
}

// ImageArchiveRetag loads the image selected by the requested image reference from an
// image archive, naming it only with an app-specific tag
func ImageArchiveRetag(input ImageArchiveRetagInput) (ImageArchiveRetagResult, error) {
	requested, err := NormalizeImageReference(input.RequestedImage)
	if err != nil {
		return ImageArchiveRetagResult{}, err
	}

	tmpDir, err := os.MkdirTemp("", fmt.Sprintf("dokku-%s-image-archive", os.Getenv("DOKKU_PID")))
	if err != nil {
		return ImageArchiveRetagResult{}, fmt.Errorf("Unable to create temporary directory: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	archivePath := path.Join(tmpDir, "archive.tar")
	file, err := os.OpenFile(archivePath, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return ImageArchiveRetagResult{}, fmt.Errorf("Unable to create temporary archive: %w", err)
	}
	defer file.Close()

	size, err := io.Copy(file, input.Archive)
	if err != nil {
		return ImageArchiveRetagResult{}, fmt.Errorf("Unable to read image archive: %w", err)
	}

	scan, err := scanImageArchive(file, size)
	if err != nil {
		return ImageArchiveRetagResult{}, err
	}

	selection, err := selectArchiveImage(scan, requested)
	if err != nil {
		return ImageArchiveRetagResult{}, err
	}

	tag := ImageArchiveTag(input.AppName, selection.tagHex)
	if err := loadRewrittenArchive(file, size, scan, selection, tag); err != nil {
		return ImageArchiveRetagResult{}, err
	}

	return ImageArchiveRetagResult{Tag: tag}, nil
}

// normalizeArchiveEntryName cleans a tar entry name, rejecting absolute and parent paths
func normalizeArchiveEntryName(name string) (string, error) {
	if name == "" {
		return "", errors.New("Image archive contains an entry with an empty name")
	}
	if strings.HasPrefix(name, "/") {
		return "", fmt.Errorf("Image archive contains an absolute path: %s", name)
	}
	for _, element := range strings.Split(name, "/") {
		if element == ".." {
			return "", fmt.Errorf("Image archive contains a parent path: %s", name)
		}
	}

	cleaned := name
	for strings.HasPrefix(cleaned, "./") {
		cleaned = strings.TrimPrefix(cleaned, "./")
	}
	return path.Clean(cleaned), nil
}

// isArchiveMetadataPath returns whether a cleaned entry name is or is under a metadata file
func isArchiveMetadataPath(name string) bool {
	first := strings.SplitN(name, "/", 2)[0]
	return imageArchiveMetadataFiles[first]
}

// newArchiveReader returns a tar reader over the whole archive
func newArchiveReader(src io.ReaderAt, size int64) *tar.Reader {
	return tar.NewReader(io.NewSectionReader(src, 0, size))
}

// scanImageArchive validates an image archive and parses its metadata
func scanImageArchive(src io.ReaderAt, size int64) (*imageArchiveScan, error) {
	scan := &imageArchiveScan{
		metadata:        map[string][]byte{},
		metadataModTime: map[string]time.Time{},
	}

	entryTypes := map[string]byte{}
	directories := map[string]bool{}
	symlinks := map[string]string{}
	names := []string{}

	reader := newArchiveReader(src, size)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("Unable to read image archive: %w", err)
		}

		name, err := normalizeArchiveEntryName(header.Name)
		if err != nil {
			return nil, err
		}
		if name == "." {
			continue
		}

		if _, ok := entryTypes[name]; ok && isArchiveMetadataPath(name) {
			return nil, fmt.Errorf("Image archive contains duplicate entries for %s", name)
		}

		if isArchiveMetadataPath(name) {
			if !imageArchiveMetadataFiles[name] {
				return nil, fmt.Errorf("Image archive contains an unexpected entry: %s", name)
			}
			if header.Typeflag != tar.TypeReg {
				return nil, fmt.Errorf("Image archive entry %s is not a regular file", name)
			}
			if header.Size > imageArchiveMaxMetadataSize {
				return nil, fmt.Errorf("Image archive entry %s is too large", name)
			}
			contents, err := io.ReadAll(io.LimitReader(reader, imageArchiveMaxMetadataSize))
			if err != nil {
				return nil, fmt.Errorf("Unable to read image archive entry %s: %w", name, err)
			}
			scan.metadata[name] = contents
			scan.metadataModTime[name] = header.ModTime
		}

		switch header.Typeflag {
		case tar.TypeDir:
			directories[name] = true
		case tar.TypeLink:
			target, err := normalizeArchiveEntryName(header.Linkname)
			if err != nil {
				return nil, err
			}
			if isArchiveMetadataPath(target) {
				return nil, fmt.Errorf("Image archive entry %s links to %s", name, target)
			}
		case tar.TypeSymlink:
			if header.Linkname == "" || strings.HasPrefix(header.Linkname, "/") {
				return nil, fmt.Errorf("Image archive entry %s has an invalid link target", name)
			}
			target := path.Clean(path.Join(path.Dir(name), header.Linkname))
			if target == "." || target == ".." || strings.HasPrefix(target, "../") || isArchiveMetadataPath(target) {
				return nil, fmt.Errorf("Image archive entry %s has an invalid link target", name)
			}
			symlinks[name] = target
		}

		entryTypes[name] = header.Typeflag
		names = append(names, name)
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			directories[dir] = true
		}
	}

	for name, target := range symlinks {
		if directories[target] {
			return nil, fmt.Errorf("Image archive entry %s links to a directory", name)
		}
		if entryTypes[target] != tar.TypeReg {
			return nil, fmt.Errorf("Image archive entry %s links to a missing file", name)
		}
	}

	for _, name := range names {
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			if _, ok := symlinks[dir]; ok {
				return nil, fmt.Errorf("Image archive entry %s is under a linked path", name)
			}
		}
	}

	_, hasManifest := scan.metadata[imageArchiveManifestFile]
	_, hasIndex := scan.metadata[imageArchiveIndexFile]
	if !hasManifest && !hasIndex {
		return nil, errors.New("Unsupported image archive format")
	}

	if hasManifest {
		if err := scan.parseManifest(); err != nil {
			return nil, err
		}
	}

	if hasIndex {
		if err := scan.parseIndex(src, size); err != nil {
			return nil, err
		}
	}

	return scan, nil
}

// parseManifest parses a docker image archive manifest.json
func (scan *imageArchiveScan) parseManifest() error {
	var entries []map[string]json.RawMessage
	if err := json.Unmarshal(scan.metadata[imageArchiveManifestFile], &entries); err != nil {
		return fmt.Errorf("Unable to parse image archive manifest: %w", err)
	}

	for _, fields := range entries {
		var config string
		if err := json.Unmarshal(fields["Config"], &config); err != nil {
			return errors.New("Image archive manifest entry has an invalid config")
		}

		configHex := strings.TrimSuffix(strings.TrimPrefix(config, "blobs/sha256/"), ".json")
		if !imageArchiveHexPattern.MatchString(configHex) {
			return fmt.Errorf("Image archive manifest entry has an invalid config: %s", config)
		}

		var repoTags []string
		if raw, ok := fields["RepoTags"]; ok && string(raw) != "null" {
			if err := json.Unmarshal(raw, &repoTags); err != nil {
				return errors.New("Image archive manifest entry has invalid tags")
			}
		}

		scan.manifest = append(scan.manifest, imageArchiveManifestEntry{
			fields:       fields,
			configDigest: "sha256:" + configHex,
			repoTags:     repoTags,
		})
	}

	return nil
}

// parseIndex parses an oci index.json and maps each top-level descriptor to its configs
func (scan *imageArchiveScan) parseIndex(src io.ReaderAt, size int64) error {
	if err := json.Unmarshal(scan.metadata[imageArchiveIndexFile], &scan.indexFields); err != nil {
		return fmt.Errorf("Unable to parse image archive index: %w", err)
	}

	var manifests []map[string]json.RawMessage
	if raw, ok := scan.indexFields["manifests"]; ok {
		if err := json.Unmarshal(raw, &manifests); err != nil {
			return errors.New("Image archive index has invalid manifests")
		}
	}

	for _, fields := range manifests {
		descriptor := imageArchiveDescriptor{fields: fields, annotations: map[string]string{}}
		if err := json.Unmarshal(fields["digest"], &descriptor.digest); err != nil || !imageArchiveDigestPattern.MatchString(descriptor.digest) {
			return errors.New("Image archive index has an invalid descriptor digest")
		}
		if raw, ok := fields["mediaType"]; ok {
			if err := json.Unmarshal(raw, &descriptor.mediaType); err != nil {
				return errors.New("Image archive index has an invalid descriptor media type")
			}
		}
		if raw, ok := fields["annotations"]; ok && string(raw) != "null" {
			if err := json.Unmarshal(raw, &descriptor.annotations); err != nil {
				return errors.New("Image archive index has invalid descriptor annotations")
			}
		}
		scan.descriptors = append(scan.descriptors, descriptor)
	}

	wanted := map[string]bool{}
	for _, descriptor := range scan.descriptors {
		wanted[descriptor.digest] = true
	}
	blobs, err := readArchiveBlobs(src, size, wanted)
	if err != nil {
		return err
	}

	children := map[string]bool{}
	for _, descriptor := range scan.descriptors {
		blob, ok := blobs[descriptor.digest]
		if !ok {
			continue
		}
		config, childDigests := parseArchiveManifestBlob(blob)
		if config != "" {
			continue
		}
		for _, child := range childDigests {
			children[child] = true
		}
	}

	childBlobs, err := readArchiveBlobs(src, size, children)
	if err != nil {
		return err
	}
	for digest, blob := range childBlobs {
		blobs[digest] = blob
	}

	for i, descriptor := range scan.descriptors {
		blob, ok := blobs[descriptor.digest]
		if !ok {
			continue
		}
		config, childDigests := parseArchiveManifestBlob(blob)
		if config != "" {
			scan.descriptors[i].configs = []string{config}
			continue
		}
		for _, child := range childDigests {
			childBlob, ok := blobs[child]
			if !ok {
				continue
			}
			if childConfig, _ := parseArchiveManifestBlob(childBlob); childConfig != "" {
				scan.descriptors[i].configs = append(scan.descriptors[i].configs, childConfig)
			}
		}
	}

	return nil
}

// readArchiveBlobs reads the given blobs from an archive, verifying their digests
func readArchiveBlobs(src io.ReaderAt, size int64, digests map[string]bool) (map[string][]byte, error) {
	blobs := map[string][]byte{}
	if len(digests) == 0 {
		return blobs, nil
	}

	reader := newArchiveReader(src, size)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("Unable to read image archive: %w", err)
		}
		if header.Typeflag != tar.TypeReg || header.Size > imageArchiveMaxBlobSize {
			continue
		}

		name, err := normalizeArchiveEntryName(header.Name)
		if err != nil {
			return nil, err
		}
		digest := "sha256:" + strings.TrimPrefix(name, "blobs/sha256/")
		if !digests[digest] {
			continue
		}

		contents, err := io.ReadAll(io.LimitReader(reader, imageArchiveMaxBlobSize))
		if err != nil {
			return nil, fmt.Errorf("Unable to read image archive entry %s: %w", name, err)
		}
		sum := sha256.Sum256(contents)
		if "sha256:"+hex.EncodeToString(sum[:]) != digest {
			return nil, fmt.Errorf("Image archive entry %s does not match its digest", name)
		}
		blobs[digest] = contents
	}

	return blobs, nil
}

// parseArchiveManifestBlob returns the config digest of an image manifest, or the child
// manifest digests of an image index
func parseArchiveManifestBlob(blob []byte) (string, []string) {
	var document struct {
		Config struct {
			Digest string `json:"digest"`
		} `json:"config"`
		Manifests []struct {
			Digest string `json:"digest"`
		} `json:"manifests"`
	}
	if err := json.Unmarshal(blob, &document); err != nil {
		return "", nil
	}

	if imageArchiveDigestPattern.MatchString(document.Config.Digest) {
		return document.Config.Digest, nil
	}

	children := []string{}
	for _, manifest := range document.Manifests {
		if imageArchiveDigestPattern.MatchString(manifest.Digest) {
			children = append(children, manifest.Digest)
		}
	}
	return "", children
}

// archiveNameMatches returns whether an image name in an archive matches the requested reference
func archiveNameMatches(name string, requested ImageReference) bool {
	ref, err := NormalizeImageReference(name)
	if err != nil {
		return false
	}
	return ref.Repository == requested.Repository && ref.Tag == requested.Tag
}

// descriptorNameMatches returns whether an index descriptor is named by the requested reference
func descriptorNameMatches(descriptor imageArchiveDescriptor, requested ImageReference) bool {
	if name, ok := descriptor.annotations[imageArchiveContainerdNameAnnotation]; ok {
		return archiveNameMatches(name, requested)
	}

	refName, ok := descriptor.annotations[imageArchiveOCIRefNameAnnotation]
	if !ok {
		return false
	}
	if strings.ContainsAny(refName, "/:") {
		return archiveNameMatches(refName, requested)
	}
	return refName == requested.Tag
}

// containsString returns whether a slice contains a value
func containsString(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

// selectArchiveImage selects the image in an archive matching the requested reference
func selectArchiveImage(scan *imageArchiveScan, requested ImageReference) (imageArchiveSelection, error) {
	matchedConfigs := map[string]bool{}
	matchedDescriptors := map[string]bool{}

	for _, entry := range scan.manifest {
		if requested.Digest != "" {
			if entry.configDigest == requested.Digest {
				matchedConfigs[entry.configDigest] = true
			}
			continue
		}
		for _, repoTag := range entry.repoTags {
			if archiveNameMatches(repoTag, requested) {
				matchedConfigs[entry.configDigest] = true
			}
		}
	}

	for _, descriptor := range scan.descriptors {
		matched := false
		if requested.Digest != "" {
			matched = descriptor.digest == requested.Digest || containsString(descriptor.configs, requested.Digest)
		} else {
			matched = descriptorNameMatches(descriptor, requested)
		}
		if matched {
			matchedDescriptors[descriptor.digest] = true
		}
	}

	notFound := fmt.Errorf("Image not found in image archive: %s", requested.String())
	ambiguous := fmt.Errorf("Image reference matches more than one image in image archive: %s", requested.String())
	if len(matchedConfigs) == 0 && len(matchedDescriptors) == 0 {
		return imageArchiveSelection{}, notFound
	}
	if len(matchedConfigs) > 1 || len(matchedDescriptors) > 1 {
		return imageArchiveSelection{}, ambiguous
	}

	selection := imageArchiveSelection{manifestIndex: -1, descriptorIndex: -1}
	for i, descriptor := range scan.descriptors {
		if matchedDescriptors[descriptor.digest] {
			selection.descriptorIndex = i
			break
		}
	}

	config := ""
	for digest := range matchedConfigs {
		config = digest
	}
	if config == "" && selection.descriptorIndex >= 0 {
		configs := scan.descriptors[selection.descriptorIndex].configs
		for _, entry := range scan.manifest {
			if containsString(configs, entry.configDigest) {
				if config != "" && config != entry.configDigest {
					return imageArchiveSelection{}, ambiguous
				}
				config = entry.configDigest
			}
		}
	}

	if config != "" {
		for i, entry := range scan.manifest {
			if entry.configDigest == config {
				selection.manifestIndex = i
				break
			}
		}
	}

	if selection.descriptorIndex < 0 && config != "" {
		for i, descriptor := range scan.descriptors {
			if containsString(descriptor.configs, config) {
				selection.descriptorIndex = i
				break
			}
		}
	}

	if selection.descriptorIndex >= 0 && selection.manifestIndex >= 0 {
		configs := scan.descriptors[selection.descriptorIndex].configs
		if len(configs) > 0 && !containsString(configs, config) {
			return imageArchiveSelection{}, ambiguous
		}
	}

	if selection.manifestIndex >= 0 {
		selection.tagHex = strings.TrimPrefix(scan.manifest[selection.manifestIndex].configDigest, "sha256:")
	} else if selection.descriptorIndex >= 0 {
		selection.tagHex = strings.TrimPrefix(scan.descriptors[selection.descriptorIndex].digest, "sha256:")
	} else {
		return imageArchiveSelection{}, notFound
	}

	return selection, nil
}

// rewrittenArchiveMetadata returns the metadata files written to a rewritten archive
func rewrittenArchiveMetadata(scan *imageArchiveScan, selection imageArchiveSelection, tag string) (map[string][]byte, error) {
	files := map[string][]byte{}

	if selection.manifestIndex >= 0 {
		fields := map[string]json.RawMessage{}
		for key, value := range scan.manifest[selection.manifestIndex].fields {
			fields[key] = value
		}
		repoTags, err := json.Marshal([]string{tag})
		if err != nil {
			return nil, err
		}
		fields["RepoTags"] = repoTags
		contents, err := json.Marshal([]map[string]json.RawMessage{fields})
		if err != nil {
			return nil, err
		}
		files[imageArchiveManifestFile] = contents
	}

	if selection.descriptorIndex >= 0 {
		ref, err := NormalizeImageReference(tag)
		if err != nil {
			return nil, err
		}

		descriptor := scan.descriptors[selection.descriptorIndex]
		fields := map[string]json.RawMessage{}
		for key, value := range descriptor.fields {
			fields[key] = value
		}
		annotations := map[string]string{}
		for key, value := range descriptor.annotations {
			if key == imageArchiveContainerdNameAnnotation || key == imageArchiveOCIRefNameAnnotation || strings.HasSuffix(key, ".image.name") {
				continue
			}
			annotations[key] = value
		}
		annotations[imageArchiveContainerdNameAnnotation] = ref.String()
		annotations[imageArchiveOCIRefNameAnnotation] = ref.Tag
		rawAnnotations, err := json.Marshal(annotations)
		if err != nil {
			return nil, err
		}
		fields["annotations"] = rawAnnotations

		index := map[string]json.RawMessage{}
		for key, value := range scan.indexFields {
			index[key] = value
		}
		manifests, err := json.Marshal([]map[string]json.RawMessage{fields})
		if err != nil {
			return nil, err
		}
		index["manifests"] = manifests
		contents, err := json.Marshal(index)
		if err != nil {
			return nil, err
		}
		files[imageArchiveIndexFile] = contents

		if layout, ok := scan.metadata[imageArchiveLayoutFile]; ok {
			files[imageArchiveLayoutFile] = layout
		}
	}

	return files, nil
}

// writeRewrittenArchive writes a copy of an archive whose only image name is the given tag
func writeRewrittenArchive(w io.Writer, src io.ReaderAt, size int64, scan *imageArchiveScan, selection imageArchiveSelection, tag string) error {
	files, err := rewrittenArchiveMetadata(scan, selection, tag)
	if err != nil {
		return err
	}

	writer := tar.NewWriter(w)
	reader := newArchiveReader(src, size)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("Unable to read image archive: %w", err)
		}

		name, err := normalizeArchiveEntryName(header.Name)
		if err != nil {
			return err
		}
		if imageArchiveMetadataFiles[name] {
			continue
		}

		if err := writer.WriteHeader(header); err != nil {
			return fmt.Errorf("Unable to write image archive: %w", err)
		}
		if _, err := io.Copy(writer, reader); err != nil {
			return fmt.Errorf("Unable to write image archive: %w", err)
		}
	}

	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		modTime := scan.metadataModTime[name]
		if modTime.IsZero() {
			modTime = time.Unix(0, 0)
		}
		header := &tar.Header{
			Name:     name,
			Typeflag: tar.TypeReg,
			Mode:     0644,
			Size:     int64(len(files[name])),
			ModTime:  modTime,
		}
		if err := writer.WriteHeader(header); err != nil {
			return fmt.Errorf("Unable to write image archive: %w", err)
		}
		if _, err := writer.Write(files[name]); err != nil {
			return fmt.Errorf("Unable to write image archive: %w", err)
		}
	}

	return writer.Close()
}

// loadRewrittenArchive loads a rewritten archive into docker and verifies the loaded names
func loadRewrittenArchive(src io.ReaderAt, size int64, scan *imageArchiveScan, selection imageArchiveSelection, tag string) error {
	pipeReader, pipeWriter := io.Pipe()
	go func() {
		pipeWriter.CloseWithError(writeRewrittenArchive(pipeWriter, src, size, scan, selection, tag))
	}()

	result, err := CallExecCommand(ExecCommandInput{
		Command:      DockerBin(),
		Args:         []string{"image", "load"},
		Stdin:        pipeReader,
		StdoutWriter: os.Stderr,
		StreamStderr: true,
	})
	pipeReader.Close()
	if err != nil {
		return fmt.Errorf("Unable to load image archive: %w", err)
	}

	return verifyLoadedImageNames(result.Stdout, tag)
}

// verifyLoadedImageNames ensures every image name docker reports loading is the given tag
func verifyLoadedImageNames(output string, tag string) error {
	expected, err := NormalizeImageReference(tag)
	if err != nil {
		return err
	}

	found := false
	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		matches := imageArchiveLoadedPattern.FindStringSubmatch(strings.TrimSpace(scanner.Text()))
		if matches == nil {
			continue
		}
		loaded, err := NormalizeImageReference(matches[1])
		if err != nil || loaded.String() != expected.String() {
			return fmt.Errorf("Unexpected image name loaded from image archive: %s", matches[1])
		}
		found = true
	}

	if !found && !VerifyImage(tag) {
		return fmt.Errorf("Image was not loaded from image archive: %s", tag)
	}

	return nil
}
