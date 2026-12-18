package storage

import (
	"os"
	"path/filepath"
	"testing"

	. "github.com/onsi/gomega"
)

func setupHostPathStorage(t *testing.T) string {
	t.Helper()
	withTempLibRoot(t)
	storageDir := filepath.Clean(GetStorageDirectory())
	if err := os.MkdirAll(storageDir, 0755); err != nil {
		t.Fatalf("mkdir storage dir: %v", err)
	}
	return storageDir
}

func TestValidateHostPathForCallerNonRoot(t *testing.T) {
	RegisterTestingT(t)
	storageDir := setupHostPathStorage(t)
	t.Setenv("SSH_USER", "dokku")

	Expect(os.Symlink(t.TempDir(), filepath.Join(storageDir, "link"))).To(Succeed())

	for _, path := range []string{
		filepath.Join(storageDir, "app-data"),
		filepath.Join(storageDir, "_cache"),
		filepath.Join(storageDir, "app-data") + "/",
	} {
		Expect(ValidateHostPathForCaller(path)).To(Succeed(), path)
	}

	for _, path := range []string{
		filepath.Join(storageDir, "a", "b"),
		storageDir + "/../config",
		storageDir + "-2/x",
		filepath.Join(storageDir, "link"),
		filepath.Join(storageDir, "link") + "/",
		"/etc",
		"myvol",
		"rel/path",
		storageDir + "/..",
		storageDir,
		filepath.Join(storageDir, ".hidden"),
		filepath.Join(storageDir, "a b"),
	} {
		err := ValidateHostPathForCaller(path)
		Expect(err).To(HaveOccurred(), path)
		Expect(err.Error()).To(Equal("Host paths must be a directory in " + storageDir + ", run the command as root on the Dokku server to use other paths"))
	}
}

func TestValidateHostPathForCallerRoot(t *testing.T) {
	RegisterTestingT(t)
	storageDir := setupHostPathStorage(t)
	t.Setenv("SSH_USER", "root")

	Expect(os.Symlink(t.TempDir(), filepath.Join(storageDir, "link"))).To(Succeed())

	for _, path := range []string{
		filepath.Join(storageDir, "app-data"),
		filepath.Join(storageDir, "a", "b"),
		storageDir + "/../config",
		storageDir + "-2/x",
		filepath.Join(storageDir, "link"),
		"/etc",
		"myvol",
		"rel/path",
		storageDir + "/..",
		filepath.Join(storageDir, ".hidden"),
		filepath.Join(storageDir, "a b"),
	} {
		Expect(ValidateHostPathForCaller(path)).To(Succeed(), path)
	}
}

func TestCommandCreateHostPathNonRoot(t *testing.T) {
	RegisterTestingT(t)
	storageDir := setupHostPathStorage(t)
	t.Setenv("SSH_USER", "dokku")

	err := CommandCreate(CommandCreateInput{Name: "outside", Path: "/etc"})
	Expect(err).To(HaveOccurred())
	Expect(err.Error()).To(ContainSubstring("run the command as root on the Dokku server"))
	Expect(EntryExists("outside")).To(BeFalse())

	err = CommandCreate(CommandCreateInput{Name: "outside-k3s", Path: "/etc", Scheduler: SchedulerK3s, Size: "1Gi"})
	Expect(err).To(HaveOccurred())
	Expect(err.Error()).To(ContainSubstring("run the command as root on the Dokku server"))
	Expect(EntryExists("outside-k3s")).To(BeFalse())

	Expect(CommandCreate(CommandCreateInput{Name: "inside", Path: filepath.Join(storageDir, "x")})).To(Succeed())
	entry, err := LoadEntry("inside")
	Expect(err).NotTo(HaveOccurred())
	Expect(entry.HostPath).To(Equal(filepath.Join(storageDir, "x")))

	Expect(CommandCreate(CommandCreateInput{Name: "trailing", Path: filepath.Join(storageDir, "y") + "/"})).To(Succeed())
	entry, err = LoadEntry("trailing")
	Expect(err).NotTo(HaveOccurred())
	Expect(entry.HostPath).To(Equal(filepath.Join(storageDir, "y")))

	Expect(CommandCreate(CommandCreateInput{Name: "default"})).To(Succeed())
}

func TestCommandMountHostPathNonRoot(t *testing.T) {
	RegisterTestingT(t)
	setupTestApp(t, "demo")
	storageDir := filepath.Clean(GetStorageDirectory())
	t.Setenv("SSH_USER", "dokku")

	err := CommandMount(CommandMountInput{AppName: "demo", NameOrPath: "/etc:/x"})
	Expect(err).To(HaveOccurred())
	Expect(err.Error()).To(ContainSubstring("run the command as root on the Dokku server"))

	Expect(SaveEntry(&Entry{Name: "outside", Scheduler: SchedulerDockerLocal, HostPath: "/etc"})).To(Succeed())
	err = CommandMount(CommandMountInput{AppName: "demo", NameOrPath: "outside", ContainerDir: "/x"})
	Expect(err).To(HaveOccurred())
	Expect(err.Error()).To(ContainSubstring("run the command as root on the Dokku server"))

	for _, spec := range []string{"outside:/x", "/etc:/x"} {
		err = CommandMount(CommandMountInput{AppName: "demo", Replace: true, Specs: []string{spec}})
		Expect(err).To(HaveOccurred(), spec)
		Expect(err.Error()).To(ContainSubstring("run the command as root on the Dokku server"), spec)
	}

	Expect(CommandMount(CommandMountInput{AppName: "demo", NameOrPath: storageDir + "/app-data:/data"})).To(Succeed())

	attachments, err := LoadAttachments("demo")
	Expect(err).NotTo(HaveOccurred())
	Expect(attachments).To(HaveLen(1))
	Expect(attachments[0].ContainerPath).To(Equal("/data"))
}

func TestCommandMountIdenticalAttachmentNonRoot(t *testing.T) {
	RegisterTestingT(t)
	setupTestApp(t, "demo")

	t.Setenv("SSH_USER", "root")
	Expect(CommandMount(CommandMountInput{AppName: "demo", NameOrPath: "/etc:/x:ro"})).To(Succeed())
	entryName := LegacyMountToEntry("/etc:/x:ro").Name

	t.Setenv("SSH_USER", "dokku")

	Expect(CommandMount(CommandMountInput{
		AppName:      "demo",
		NameOrPath:   entryName,
		ContainerDir: "/x",
		Readonly:     true,
		Phases:       []string{PhaseRun, PhaseDeploy},
	})).To(Succeed())

	Expect(CommandMount(CommandMountInput{AppName: "demo", Replace: true, Specs: []string{entryName + ":/x:ro"}})).To(Succeed())

	for name, input := range map[string]CommandMountInput{
		"drop readonly": {AppName: "demo", NameOrPath: entryName, ContainerDir: "/x"},
		"deploy only":   {AppName: "demo", NameOrPath: entryName, ContainerDir: "/x", Readonly: true, Phases: []string{PhaseDeploy}},
		"options":       {AppName: "demo", NameOrPath: entryName, ContainerDir: "/x", Readonly: true, VolumeOptions: "rshared"},
		"replace rw":    {AppName: "demo", Replace: true, Specs: []string{entryName + ":/x"}},
	} {
		err := CommandMount(input)
		Expect(err).To(HaveOccurred(), name)
		Expect(err.Error()).To(ContainSubstring("run the command as root on the Dokku server"), name)
	}

	attachments, err := LoadAttachments("demo")
	Expect(err).NotTo(HaveOccurred())
	Expect(attachments).To(HaveLen(1))
	Expect(attachments[0].Readonly).To(BeTrue())
}

func TestAppHasIdenticalAttachmentDefaultProcessType(t *testing.T) {
	RegisterTestingT(t)
	setupTestApp(t, "demo")

	Expect(SaveAttachments("demo", []*Attachment{{
		EntryName:     "outside",
		ContainerPath: "/x",
		Phases:        []string{PhaseDeploy, PhaseRun},
	}})).To(Succeed())

	identical, err := appHasIdenticalAttachment("demo", &Attachment{
		EntryName:     "outside",
		ContainerPath: "/x",
		Phases:        []string{PhaseRun, PhaseDeploy},
		ProcessType:   DefaultProcessType,
	})
	Expect(err).NotTo(HaveOccurred())
	Expect(identical).To(BeTrue())
}

func TestCommandExecHostPathNonRoot(t *testing.T) {
	RegisterTestingT(t)
	setupHostPathStorage(t)
	t.Setenv("SSH_USER", "dokku")

	Expect(SaveEntry(&Entry{Name: "outside", Scheduler: SchedulerDockerLocal, HostPath: "/etc"})).To(Succeed())

	err := CommandExec(CommandExecInput{Name: "outside"})
	Expect(err).To(HaveOccurred())
	Expect(err.Error()).To(ContainSubstring("run the command as root on the Dokku server"))
}
