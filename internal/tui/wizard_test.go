package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/x/ansi"

	"github.com/frostyard/firn/internal/disk"
	"github.com/frostyard/firn/internal/platform"
	"github.com/frostyard/firn/internal/recipe"
)

func TestWelcomeTitle(t *testing.T) {
	w := &wizard{}
	form := w.welcomeForm().WithWidth(80)
	form.Init()
	view := ansi.Strip(form.View())
	for line := range strings.SplitSeq(view, "\n") {
		if strings.Trim(line, "┃│| \t") == "snosi installer" {
			return
		}
	}
	t.Fatalf("welcome title does not match the terminal driver's screen check:\n%s", view)
}

func TestWizardPageModelShiftTabGoesBack(t *testing.T) {
	form := huh.NewForm(huh.NewGroup(huh.NewInput()))
	m := &wizardPageModel{form: form}

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})

	if !updated.(*wizardPageModel).back {
		t.Fatal("Shift-Tab did not request the previous wizard page")
	}
	msg := cmd()
	if _, ok := msg.(tea.QuitMsg); !ok {
		t.Fatalf("Shift-Tab command returned %T, want tea.QuitMsg", msg)
	}
}

func TestWizardPageModelShiftTabMovesToPreviousField(t *testing.T) {
	form := huh.NewForm(huh.NewGroup(huh.NewInput(), huh.NewInput()))
	m := &fieldBackAfterInit{
		wizardPageModel: &wizardPageModel{form: form},
	}
	result, err := tea.NewProgram(m, tea.WithInput(nil), tea.WithoutRenderer()).Run()
	if err != nil {
		t.Fatal(err)
	}
	finished := result.(*fieldBackAfterInit)
	if finished.setupFailed {
		t.Fatal("test setup did not focus the second field")
	}
	if finished.back {
		t.Fatal("Shift-Tab on a later field requested the previous wizard page")
	}
	if !finished.moved {
		t.Fatal("Shift-Tab did not focus the previous field")
	}
}

func TestWizardPageModelShiftTabSkipsLeadingNote(t *testing.T) {
	form := huh.NewForm(huh.NewGroup(
		huh.NewNote().Description("Review"),
		huh.NewSelect[string]().Options(huh.NewOption("Install", "install")),
	))
	m := &wizardPageModel{form: form}
	result, err := tea.NewProgram(shiftTabAfterInit{wizardPageModel: m},
		tea.WithInput(nil),
		tea.WithoutRenderer(),
	).Run()
	if err != nil {
		t.Fatal(err)
	}
	if !result.(*wizardPageModel).back {
		t.Fatal("Shift-Tab on the first interactive field did not request the previous wizard page")
	}
}

type shiftTabAfterInit struct {
	*wizardPageModel
}

func (m shiftTabAfterInit) Init() tea.Cmd {
	return tea.Sequence(
		m.wizardPageModel.Init(),
		func() tea.Msg { return tea.KeyMsg{Type: tea.KeyShiftTab} },
	)
}

type startFieldBackMsg struct{}

type fieldBackAfterInit struct {
	*wizardPageModel
	first        huh.Field
	shiftTabSent bool
	moved        bool
	setupFailed  bool
}

func (m *fieldBackAfterInit) Init() tea.Cmd {
	return tea.Sequence(
		m.wizardPageModel.Init(),
		func() tea.Msg { return startFieldBackMsg{} },
	)
}

func (m *fieldBackAfterInit) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(startFieldBackMsg); ok {
		m.first = m.form.GetFocusedField()
		m.form.NextField()
		if m.form.GetFocusedField() == m.first {
			m.setupFailed = true
			return m, tea.Quit
		}
		m.shiftTabSent = true
		_, cmd := m.wizardPageModel.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
		return m, cmd
	}
	_, cmd := m.wizardPageModel.Update(msg)
	if m.shiftTabSent && m.form.GetFocusedField() == m.first {
		m.moved = true
		return m, tea.Quit
	}
	return m, cmd
}

func TestPreviousPage(t *testing.T) {
	tests := []struct {
		name    string
		current wizardPage
		want    wizardPage
	}{
		{name: "welcome stays at welcome", current: pageWelcome, want: pageWelcome},
		{name: "image returns to welcome", current: pageImage, want: pageWelcome},
		{name: "ordinary page decrements", current: pageSecurity, want: pageFilesystem},
		{name: "review returns to flatpaks", current: pageReview, want: pageFlatpaks},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := previousPage(tt.current); got != tt.want {
				t.Fatalf("previousPage(%v) = %v, want %v", tt.current, got, tt.want)
			}
		})
	}
}

func TestSetEntryResetsOnlyImageDerivedDefaults(t *testing.T) {
	first := CatalogEntry{Family: recipe.FamilyBootc, Name: "first"}
	w := &wizard{c: wizardChoices{
		entry:           first,
		userInitialized: true,
		groups:          []string{"docker"},
	}}

	w.setEntry(first)
	if !w.c.userInitialized {
		t.Fatal("reselecting the same image reset user choices")
	}

	w.setEntry(CatalogEntry{Family: recipe.FamilyBootc, Name: "second"})
	if w.c.userInitialized {
		t.Fatal("changing images retained the prior image's initialized user defaults")
	}
}

func TestRunWizardRejectsNonUEFIBeforeCatalogOrChoices(t *testing.T) {
	rec, err := RunWizard(context.Background(), WizardOpts{UEFI: false})
	if !errors.Is(err, platform.ErrUEFIRequired) {
		t.Fatalf("RunWizard error = %v, want shared UEFI diagnostic", err)
	}
	if rec != nil {
		t.Fatalf("RunWizard returned recipe on unsupported machine: %+v", rec)
	}
}

func TestRunWizardRejectsInvalidProvidedCatalogBeforeUI(t *testing.T) {
	rec, err := RunWizard(context.Background(), WizardOpts{
		UEFI: true,
		Catalog: []CatalogEntry{{
			Family: recipe.FamilyBootc,
			Name:   "broken",
			Ref:    "ghcr.io/foo bar:latest",
		}},
	})
	if err == nil || !strings.Contains(err.Error(), "image.ref") {
		t.Fatalf("RunWizard error = %v, want canonical image.ref rejection", err)
	}
	if rec != nil {
		t.Fatalf("RunWizard returned recipe for invalid catalog: %+v", rec)
	}
}

func TestRunWizardRequiresSessionDirectoryBeforeUI(t *testing.T) {
	rec, err := RunWizard(context.Background(), WizardOpts{
		UEFI:    true,
		Catalog: []CatalogEntry{bootcEntry()},
	})
	if err == nil || !strings.Contains(err.Error(), "session directory is required") {
		t.Fatalf("RunWizard error = %v, want session-directory rejection", err)
	}
	if rec != nil {
		t.Fatalf("RunWizard returned recipe without session ownership: %+v", rec)
	}
}

func bootcEntry() CatalogEntry {
	return CatalogEntry{Family: recipe.FamilyBootc, Name: "snow", Description: "d", Ref: "ghcr.io/frostyard/snow:latest"}
}

func baseChoices(entry CatalogEntry) wizardChoices {
	return wizardChoices{
		entry:      entry,
		disk:       "/dev/vdz",
		hostname:   "frost01",
		locale:     "en_US.UTF-8",
		timezone:   "America/Chicago",
		keyboard:   "us",
		encryption: "none",
	}
}

// TestAssembleRecipeMatrix is the spec-rule-5 guarantee: every
// family x encryption (x mok, x filesystem) combination the wizard can
// produce validates cleanly against recipe.Validate with the matching
// machine env.
func TestAssembleRecipeMatrix(t *testing.T) {
	withUser := func(c wizardChoices) wizardChoices {
		c.createUser = true
		c.username = "bjk"
		c.fullname = "Brian K"
		c.password = "hunter2"
		c.groups = []string{"sudo"}
		c.extraGroups = "libvirt, docker"
		c.userSSHKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIKq7 test@host"
		return c
	}
	cases := []struct {
		name string
		c    wizardChoices
		env  recipe.Env
	}{
		{
			name: "bootc none xfs",
			c: func() wizardChoices {
				c := baseChoices(bootcEntry())
				c.filesystem = "xfs"
				return c
			}(),
		},
		{
			name: "bootc luks-passphrase ext4 user",
			c: func() wizardChoices {
				c := withUser(baseChoices(bootcEntry()))
				c.filesystem = "ext4"
				c.encryption = "luks-passphrase"
				c.passphrase = "s3cret"
				return c
			}(),
		},
		{
			name: "bootc tpm2-luks btrfs subvolumes",
			c: func() wizardChoices {
				c := baseChoices(bootcEntry())
				c.filesystem = "btrfs"
				c.btrfsSubvolumes = true
				c.encryption = "tpm2-luks"
				c.coreFlatpaks = true
				c.flatpaksRaw = "org.mozilla.firefox org.gnome.Maps"
				return c
			}(),
			env: recipe.Env{TPM: true},
		},
		{
			name: "bootc tpm2-luks-passphrase btrfs user",
			c: func() wizardChoices {
				c := withUser(baseChoices(bootcEntry()))
				c.filesystem = "btrfs"
				c.encryption = "tpm2-luks-passphrase"
				c.passphrase = "s3cret"
				c.rootSSHKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIKq7 root@host"
				return c
			}(),
			env: recipe.Env{TPM: true},
		},
		{
			name: "bootc secure boot mok enroll",
			c: func() wizardChoices {
				c := baseChoices(bootcEntry())
				c.filesystem = "btrfs"
				c.mok = "enroll"
				c.mokPassword = "mok-pw"
				return c
			}(),
			env: recipe.Env{SecureBoot: true},
		},
		{
			name: "bootc secure boot mok skip",
			c: func() wizardChoices {
				c := baseChoices(bootcEntry())
				c.filesystem = "btrfs"
				c.mok = "skip"
				return c
			}(),
			env: recipe.Env{SecureBoot: true},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec, err := assembleRecipe(tc.c, t.TempDir())
			if err != nil {
				t.Fatalf("assembleRecipe: %v", err)
			}
			reviewed, err := marshalAssembled(rec)
			if err != nil {
				t.Fatalf("marshalAssembled: %v", err)
			}
			if issues := validateAssembled(reviewed, tc.env); len(issues) != 0 {
				t.Fatalf("assembled recipe has validation issues (wizard bug):\n%v\nTOML:\n%s", issues, reviewed)
			}
		})
	}
}

// TestAssembleRecipeRoundTrip checks that the rendered TOML re-parses
// into the identical recipe struct — the wizard's output and headless
// mode see the same install.
func TestAssembleRecipeRoundTrip(t *testing.T) {
	c := baseChoices(bootcEntry())
	c.filesystem = "btrfs"
	c.btrfsSubvolumes = true
	c.encryption = "luks-passphrase"
	c.passphrase = "s3cret"
	c.createUser = true
	c.username = "bjk"
	c.password = "hunter2"
	c.groups = []string{"sudo"}
	c.coreFlatpaks = true
	c.flatpaksRaw = "org.mozilla.firefox"

	rec, err := assembleRecipe(c, t.TempDir())
	if err != nil {
		t.Fatalf("assembleRecipe: %v", err)
	}
	if rec.Version != 2 {
		t.Fatalf("wizard version = %d, want 2", rec.Version)
	}
	reviewed, err := marshalAssembled(rec)
	if err != nil {
		t.Fatalf("marshalAssembled: %v", err)
	}
	if !strings.Contains(string(reviewed), "version = 2") {
		t.Fatalf("reviewed recipe lacks v2: %s", reviewed)
	}
	l, err := recipe.Parse(reviewed)
	if err != nil {
		t.Fatalf("re-parsing rendered TOML: %v", err)
	}
	if !reflect.DeepEqual(&l.Recipe, rec) {
		t.Errorf("round trip changed the recipe:\nassembled: %+v\nreparsed:  %+v", rec, &l.Recipe)
	}
}

func TestAssembleRecipeCarriesCatalogCosignKey(t *testing.T) {
	key := filepath.Join(t.TempDir(), "cosign.pub")
	if err := os.WriteFile(key, []byte("public key"), 0o644); err != nil {
		t.Fatal(err)
	}
	entry := bootcEntry()
	entry.CosignPubKey = key
	c := baseChoices(entry)
	c.filesystem = "btrfs"
	rec, err := assembleRecipe(c, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if rec.Image.CosignPubKey != key {
		t.Fatalf("cosign key = %q, want catalog key %q", rec.Image.CosignPubKey, key)
	}
	reviewed, err := marshalAssembled(rec)
	if err != nil {
		t.Fatal(err)
	}
	if issues := validateAssembled(reviewed, recipe.Env{}); len(issues) != 0 {
		t.Fatalf("catalog trust recipe failed validation: %v", issues)
	}
}

func TestAssembleRecipeAdvancedImageOptions(t *testing.T) {
	assertValid := func(t *testing.T, rec *recipe.Recipe) {
		t.Helper()
		reviewed, err := marshalAssembled(rec)
		if err != nil {
			t.Fatal(err)
		}
		if issues := validateAssembled(reviewed, recipe.Env{}); len(issues) != 0 {
			t.Fatalf("advanced wizard recipe failed canonical validation: %v", issues)
		}
	}

	t.Run("bootc", func(t *testing.T) {
		c := baseChoices(bootcEntry())
		c.filesystem = "btrfs"
		c.advancedImage = true
		c.targetRef = " ghcr.io/frostyard/snow:stable "
		c.bootloader = "grub2"
		rec, err := assembleRecipe(c, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if rec.Image.TargetRef != "ghcr.io/frostyard/snow:stable" || rec.Target.Bootloader != "grub2" {
			t.Fatalf("bootc advanced fields = target_ref:%q bootloader:%q", rec.Image.TargetRef, rec.Target.Bootloader)
		}
		assertValid(t, rec)
	})

	t.Run("disabled ignores stale answers", func(t *testing.T) {
		c := baseChoices(bootcEntry())
		c.filesystem = "btrfs"
		c.targetRef = "ghcr.io/frostyard/snow:stable"
		c.bootloader = "grub2"
		rec, err := assembleRecipe(c, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if rec.Image.TargetRef != "" || rec.Target.Bootloader != "" {
			t.Fatalf("disabled advanced page leaked fields: %+v %+v", rec.Image, rec.Target)
		}
	})
}

func TestAssembleRecipeSecretFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "secrets")
	c := baseChoices(bootcEntry())
	c.filesystem = "ext4"
	c.encryption = "tpm2-luks"
	c.mok = "enroll"
	c.mokPassword = "mok-pw"
	c.createUser = true
	c.username = "bjk"
	c.password = "hunter2"

	rec, err := assembleRecipe(c, dir)
	if err != nil {
		t.Fatalf("assembleRecipe: %v", err)
	}
	di, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat secrets dir: %v", err)
	}
	if got := di.Mode().Perm(); got != 0o700 {
		t.Errorf("secrets dir mode = %o, want 700", got)
	}
	checkSecret := func(path, want string) {
		t.Helper()
		if path == "" {
			t.Fatal("secret file path not set in recipe")
		}
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
		if got := fi.Mode().Perm(); got != 0o600 {
			t.Errorf("%s mode = %o, want 600", path, got)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if string(data) != want {
			t.Errorf("%s content = %q, want %q", path, data, want)
		}
	}
	checkSecret(rec.Security.MokPasswordFile, "mok-pw")
	checkSecret(rec.System.User.PasswordFile, "hunter2")

	// bootc passphrase file too.
	cb := baseChoices(bootcEntry())
	cb.filesystem = "btrfs"
	cb.encryption = "luks-passphrase"
	cb.passphrase = "  disk passphrase  "
	recb, err := assembleRecipe(cb, dir)
	if err != nil {
		t.Fatalf("assembleRecipe (bootc): %v", err)
	}
	checkSecret(recb.Security.PassphraseFile, "  disk passphrase  ")
}

func TestAssembleRecipeSessionsDoNotOverwriteSecrets(t *testing.T) {
	root := t.TempDir()
	assemble := func(name, secret string) *recipe.Recipe {
		t.Helper()
		c := baseChoices(bootcEntry())
		c.filesystem = "btrfs"
		c.encryption = "luks-passphrase"
		c.passphrase = secret + "-passphrase"
		c.mok = "enroll"
		c.mokPassword = secret + "-mok"
		c.createUser = true
		c.username = name
		c.password = secret + "-user"
		rec, err := assembleRecipe(c, filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return rec
	}
	first := assemble("first", "alpha")
	second := assemble("second", "beta")
	checks := []struct {
		path, dir, want string
	}{
		{first.Security.PassphraseFile, "first", "alpha-passphrase"},
		{first.Security.MokPasswordFile, "first", "alpha-mok"},
		{first.System.User.PasswordFile, "first", "alpha-user"},
		{second.Security.PassphraseFile, "second", "beta-passphrase"},
		{second.Security.MokPasswordFile, "second", "beta-mok"},
		{second.System.User.PasswordFile, "second", "beta-user"},
	}
	for _, check := range checks {
		if filepath.Dir(check.path) != filepath.Join(root, check.dir) {
			t.Fatalf("secret path %q escaped session %q", check.path, check.dir)
		}
		data, err := os.ReadFile(check.path)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != check.want {
			t.Fatalf("secret %s = %q, want %q", check.path, data, check.want)
		}
	}
}

func TestCleanupSecretFilesRemovesAbandonedReviewSecrets(t *testing.T) {
	dir := t.TempDir()
	c := baseChoices(bootcEntry())
	c.filesystem = "btrfs"
	c.encryption = "luks-passphrase"
	c.passphrase = "abandoned-passphrase"
	c.mok = "enroll"
	c.mokPassword = "abandoned-mok"
	c.createUser = true
	c.username = "abandoned"
	c.password = "abandoned-user"
	if _, err := assembleRecipe(c, dir); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(dir, "catalog-note")
	if err := os.WriteFile(keep, []byte("not a secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cleanupSecretFiles(dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range generatedSecretNames {
		if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("abandoned secret %q remains: %v", name, err)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("cleanup removed unrelated session file: %v", err)
	}
}

func TestAssembleRecipeWizardBugGuards(t *testing.T) {
	dir := t.TempDir()

	c := baseChoices(bootcEntry())
	c.filesystem = "btrfs"
	c.encryption = "luks-passphrase" // no passphrase provided
	if _, err := assembleRecipe(c, dir); err == nil {
		t.Error("passphrase mode without passphrase: want error, got nil")
	}

	c = baseChoices(bootcEntry())
	c.filesystem = "ext4"
	c.mok = "enroll" // no MOK password provided
	if _, err := assembleRecipe(c, dir); err == nil {
		t.Error("mok enroll without password: want error, got nil")
	}

	c = baseChoices(bootcEntry())
	c.filesystem = "ext4"
	c.createUser = true
	c.username = "bjk" // no password provided
	if _, err := assembleRecipe(c, dir); err == nil {
		t.Error("user without password: want error, got nil")
	}

	c = baseChoices(CatalogEntry{Family: "weird", Name: "x"})
	if _, err := assembleRecipe(c, dir); err == nil {
		t.Error("unknown family: want error, got nil")
	}

	c = baseChoices(bootcEntry())
	c.filesystem = "btrfs"
	c.encryption = "luks-passphrase"
	c.passphrase = " \t "
	if _, err := assembleRecipe(c, dir); err == nil {
		t.Error("whitespace-only passphrase: want error, got nil")
	}

	c = baseChoices(bootcEntry())
	c.filesystem = "ext4"
	c.mok = "enroll"
	c.mokPassword = " \t "
	if _, err := assembleRecipe(c, dir); err == nil {
		t.Error("whitespace-only MOK password: want error, got nil")
	}

	c = baseChoices(bootcEntry())
	c.filesystem = "ext4"
	c.createUser = true
	c.username = "bjk"
	c.password = " \t "
	if _, err := assembleRecipe(c, dir); err == nil {
		t.Error("whitespace-only user password: want error, got nil")
	}
}

func TestWizardInteractiveBranchContracts(t *testing.T) {
	t.Run("review start-over quit and install", func(t *testing.T) {
		for _, tc := range []struct {
			action          string
			startOver, quit bool
		}{
			{action: actionInstall},
			{action: actionStartOver, startOver: true},
			{action: actionQuit, quit: true},
		} {
			startOver, quit := reviewAction(tc.action)
			if startOver != tc.startOver || quit != tc.quit {
				t.Errorf("reviewAction(%q) = (%v,%v), want (%v,%v)", tc.action, startOver, quit, tc.startOver, tc.quit)
			}
		}
	})

	t.Run("disk refusal and rescan", func(t *testing.T) {
		reasons := map[string]string{"/dev/vda": "it is the disk this system is running from", "/dev/vdb": ""}
		if err := diskChoiceError(reasons, "/dev/vda"); err == nil || !strings.Contains(err.Error(), "cannot install") {
			t.Fatalf("refused disk error = %v", err)
		}
		if err := diskChoiceError(reasons, "/dev/vdb"); err != nil {
			t.Fatalf("acceptable disk rejected: %v", err)
		}
		if !isRescanChoice(rescanValue) || isRescanChoice("/dev/vdb") {
			t.Fatal("rescan sentinel branch is ambiguous with a real disk")
		}
	})

	t.Run("no user", func(t *testing.T) {
		c := baseChoices(bootcEntry())
		c.filesystem = "ext4"
		rec, err := assembleRecipe(c, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if rec.System.User != nil {
			t.Fatalf("declined user creation produced %+v", rec.System.User)
		}
	})

	t.Run("alternate filesystem with TPM encryption", func(t *testing.T) {
		c := baseChoices(bootcEntry())
		c.filesystem = "xfs"
		c.encryption = "tpm2-luks"
		rec, err := assembleRecipe(c, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if rec.Target.Filesystem != "xfs" || rec.Security.Encryption != "tpm2-luks" {
			t.Fatalf("alternate TPM recipe = %+v", rec)
		}
		reviewed, err := marshalAssembled(rec)
		if err != nil {
			t.Fatal(err)
		}
		if issues := validateAssembled(reviewed, recipe.Env{TPM: true}); len(issues) != 0 {
			t.Fatalf("alternate TPM recipe failed validation: %v", issues)
		}
	})

	t.Run("Secure Boot MOK enrollment", func(t *testing.T) {
		c := baseChoices(bootcEntry())
		c.filesystem = "btrfs"
		c.mok = "enroll"
		c.mokPassword = "one-time-password"
		rec, err := assembleRecipe(c, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if rec.Security.Mok != "enroll" || rec.Security.MokPasswordFile == "" {
			t.Fatalf("MOK enrollment recipe = %+v", rec.Security)
		}
		reviewed, err := marshalAssembled(rec)
		if err != nil {
			t.Fatal(err)
		}
		if issues := validateAssembled(reviewed, recipe.Env{SecureBoot: true}); len(issues) != 0 {
			t.Fatalf("MOK enrollment recipe failed validation: %v", issues)
		}
	})
}

func TestSecurityFormInitialSelectionsAndRebuild(t *testing.T) {
	for _, tc := range []struct {
		entry       CatalogEntry
		alternative string
	}{
		{entry: bootcEntry(), alternative: "luks-passphrase"},
	} {
		w := &wizard{
			opts: WizardOpts{Machine: recipe.Env{SecureBoot: true}},
			c:    wizardChoices{entry: tc.entry},
		}
		w.securityForm()
		if w.c.encryption != "none" {
			t.Errorf("%s encryption initial selection = %q, want none", tc.entry.Family, w.c.encryption)
		}
		if w.c.mok != "enroll" {
			t.Errorf("%s Secure Boot MOK initial selection = %q, want enroll", tc.entry.Family, w.c.mok)
		}
		w.c.encryption = tc.alternative
		w.c.mok = "skip"
		w.securityForm()
		if w.c.encryption != tc.alternative || w.c.mok != "skip" {
			t.Errorf("%s rebuilt security form changed answers: encryption=%q mok=%q", tc.entry.Family, w.c.encryption, w.c.mok)
		}
	}

	// Preserve an explicit choice when rebuilding the form, and do not
	// populate a MOK choice when Secure Boot is inactive.
	w := &wizard{opts: WizardOpts{Machine: recipe.Env{SecureBoot: true}}, c: wizardChoices{entry: bootcEntry()}}
	w.c.mok = "skip"
	w.securityForm()
	if w.c.mok != "skip" {
		t.Fatalf("explicit MOK choice changed to %q", w.c.mok)
	}
	w.opts.Machine.SecureBoot = false
	w.c.mok = ""
	w.securityForm()
	if w.c.mok != "" {
		t.Fatalf("MOK defaulted without Secure Boot: %q", w.c.mok)
	}
}

func TestConfirmFormsPreserveAnswersWhenRebuilt(t *testing.T) {
	w := &wizard{}

	w.userForm()
	if !w.c.createUser || !reflect.DeepEqual(w.c.groups, []string{"sudo"}) {
		t.Fatalf("user initial selections = create=%v groups=%v, want true [sudo]", w.c.createUser, w.c.groups)
	}
	w.c.createUser = false
	w.c.groups = nil
	w.userForm()
	if w.c.createUser || len(w.c.groups) != 0 {
		t.Fatalf("rebuilt user form changed answers: create=%v groups=%v", w.c.createUser, w.c.groups)
	}

	w.flatpaksForm()
	if !w.c.coreFlatpaks {
		t.Fatal("core Flatpaks initial selection = false, want true (ADR-0019)")
	}
	w.c.coreFlatpaks = false
	w.flatpaksForm()
	if w.c.coreFlatpaks {
		t.Fatal("rebuilt Flatpak form changed a declined answer")
	}
}

func TestAdvancedImageFormsPreserveAnswersWhenRebuilt(t *testing.T) {
	bootc := &wizard{c: wizardChoices{entry: bootcEntry()}}
	bootc.advancedImageForm()
	if bootc.c.advancedImage || bootc.c.bootloader != "systemd" {
		t.Fatalf("bootc advanced initial state = enabled:%v bootloader:%q", bootc.c.advancedImage, bootc.c.bootloader)
	}
	bootc.c.advancedImage = true
	bootc.c.targetRef = "ghcr.io/frostyard/snow:stable"
	bootc.c.bootloader = "grub2"
	bootc.advancedImageForm()
	if !bootc.c.advancedImage || bootc.c.targetRef != "ghcr.io/frostyard/snow:stable" || bootc.c.bootloader != "grub2" {
		t.Fatalf("rebuilt bootc advanced form changed answers: %+v", bootc.c)
	}

}

func TestSystemFormDoesNotSeedOptionalImageDefaults(t *testing.T) {
	w := &wizard{}
	w.systemForm()
	if w.c.locale != "" || w.c.timezone != "" || w.c.keyboard != "" {
		t.Fatalf("system form seeded optional values: locale=%q timezone=%q keyboard=%q", w.c.locale, w.c.timezone, w.c.keyboard)
	}

	w.c.locale = "de_DE.UTF-8"
	w.c.timezone = "Europe/Berlin"
	w.c.keyboard = "de:nodeadkeys"
	w.systemForm()
	if w.c.locale != "de_DE.UTF-8" || w.c.timezone != "Europe/Berlin" || w.c.keyboard != "de:nodeadkeys" {
		t.Fatalf("system form changed explicit values: %+v", w.c)
	}
}

// TestReviewedTOMLScoping verifies that the canonical serializer emits only
// the recipe's family fields and never exposes wizard-entered secrets on the
// review page (spec rules 1 and 6).
func TestReviewedTOMLScoping(t *testing.T) {
	c := baseChoices(bootcEntry())
	c.filesystem = "btrfs"
	c.encryption = "luks-passphrase"
	c.passphrase = "sup3r-secret-passphrase"
	c.createUser = true
	c.username = "bjk"
	c.password = "sup3r-secret-password"
	rec, err := assembleRecipe(c, t.TempDir())
	if err != nil {
		t.Fatalf("assembleRecipe: %v", err)
	}
	reviewed, err := marshalAssembled(rec)
	if err != nil {
		t.Fatal(err)
	}
	tomlStr := string(reviewed)
	for _, banned := range []string{"product", "var_filesystem", "mok", "recovery_key_out", "sup3r-secret"} {
		if strings.Contains(tomlStr, banned) {
			t.Errorf("bootc TOML must not contain %q:\n%s", banned, tomlStr)
		}
	}

}

func TestSplitListAndMergeGroups(t *testing.T) {
	got := splitList("org.mozilla.firefox, org.gnome.Maps\ncom.spotify.Client org.mozilla.firefox")
	want := []string{"org.mozilla.firefox", "org.gnome.Maps", "com.spotify.Client"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("splitList = %v, want %v", got, want)
	}
	if splitList("  \n ") != nil {
		t.Error("splitList of blanks should be nil")
	}
	g := mergeGroups([]string{"sudo", "audio"}, "docker, sudo libvirt")
	wantG := []string{"sudo", "audio", "docker", "libvirt"}
	if !reflect.DeepEqual(g, wantG) {
		t.Errorf("mergeGroups = %v, want %v", g, wantG)
	}
}

func TestFormatDiskOption(t *testing.T) {
	d := disk.Device{
		Path:      "/dev/nvme0n1",
		Size:      2000398934016,
		Vendor:    "WDC ",
		Model:     "WD_BLACK SN850X 2000GB ",
		Serial:    "WD-ABC123",
		WWN:       "eui.0000000000000001",
		Transport: "nvme",
		Children: []disk.Device{
			{Label: "backups"},
			{Label: "backups"},
			{Label: "archive"},
		},
	}
	ok := formatDiskOption(d, "")
	for _, want := range []string{
		"/dev/nvme0n1", "1.8 TiB", "vendor=WDC", "model=WD_BLACK SN850X 2000GB",
		"serial=WD-ABC123", "wwn=eui.0000000000000001", "transport=nvme",
		"labels=backups,archive",
	} {
		if !strings.Contains(ok, want) {
			t.Errorf("formatDiskOption = %q, want it to contain %q", ok, want)
		}
	}
	if strings.Contains(ok, "REFUSED") {
		t.Errorf("acceptable disk must not be marked refused: %q", ok)
	}
	refused := formatDiskOption(d, "it has a filesystem mounted at /home")
	if !strings.Contains(refused, "REFUSED: it has a filesystem mounted at /home") {
		t.Errorf("refusal reason not shown inline: %q", refused)
	}
}

func TestHumanSize(t *testing.T) {
	cases := map[int64]string{
		512:            "512 B",
		2048:           "2.0 KiB",
		1073741824:     "1.0 GiB",
		42949672960:    "40.0 GiB",
		2199023255552:  "2.0 TiB",
		500107862016:   "465.8 GiB",
		16106127360000: "14.6 TiB",
	}
	for in, want := range cases {
		if got := humanSize(in); got != want {
			t.Errorf("humanSize(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestTimezoneSuggestions(t *testing.T) {
	dir := t.TempDir()
	mk := func(path string) {
		t.Helper()
		full := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("TZif"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk("America/Chicago")
	mk("America/Argentina/Buenos_Aires")
	mk("Europe/Berlin")
	mk("UTC")
	mk("posix/UTC")
	mk("zone.tab")
	mk("localtime")

	got := timezoneSuggestions(dir)
	has := func(z string) bool {
		for _, g := range got {
			if g == z {
				return true
			}
		}
		return false
	}
	for _, want := range []string{"America/Chicago", "America/Argentina/Buenos_Aires", "Europe/Berlin", "UTC"} {
		if !has(want) {
			t.Errorf("suggestions missing %q: %v", want, got)
		}
	}
	for _, banned := range []string{"posix/UTC", "zone.tab", "localtime"} {
		if has(banned) {
			t.Errorf("suggestions must not contain %q: %v", banned, got)
		}
	}

	if fall := timezoneSuggestions(""); len(fall) == 0 {
		t.Error("empty zoneinfo dir must fall back to the common list")
	}
}

// TestLiveValidators spot-checks the per-field validators the pages use
// so bad input is caught on the field; recipe.Validate remains the
// final authority via TestAssembleRecipeMatrix.
func TestLiveValidators(t *testing.T) {
	if err := requireNonEmpty("a password")(" \t "); err == nil {
		t.Error("whitespace-only secret accepted")
	}
	if err := validateHostnameInput("frost01.example.org"); err != nil {
		t.Errorf("valid hostname rejected: %v", err)
	}
	for _, bad := range []string{"", "-x", "x-", "a..b", strings.Repeat("a", 64)} {
		if validateHostnameInput(bad) == nil {
			t.Errorf("hostname %q accepted, want rejection", bad)
		}
	}
	if err := validateUsernameInput("bjk"); err != nil {
		t.Errorf("valid username rejected: %v", err)
	}
	for _, bad := range []string{"", "1abc", "Upper", "root", "games", strings.Repeat("a", 33)} {
		if validateUsernameInput(bad) == nil {
			t.Errorf("username %q accepted, want rejection", bad)
		}
	}
	for _, valid := range []string{"", "Ada Lovelace", "Zoë 雪"} {
		if err := validateFullnameInput(valid); err != nil {
			t.Errorf("full name %q rejected: %v", valid, err)
		}
	}
	for _, bad := range []string{"Bad:Name", "Bad\nName", "Bad\rName"} {
		if validateFullnameInput(bad) == nil {
			t.Errorf("full name %q accepted, want rejection", bad)
		}
	}
	if err := validateLocaleInput("en_US.UTF-8"); err != nil {
		t.Errorf("valid locale rejected: %v", err)
	}
	if validateLocaleInput("english") == nil {
		t.Error("locale \"english\" accepted, want rejection")
	}
	if err := validateKeyboardInput("de:T3"); err != nil {
		t.Errorf("valid keyboard rejected: %v", err)
	}
	if validateKeyboardInput("DE Layout") == nil {
		t.Error("keyboard \"DE Layout\" accepted, want rejection")
	}
	if err := validateSSHKeyInput("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIKq7 me@host"); err != nil {
		t.Errorf("valid ssh key rejected: %v", err)
	}
	if validateSSHKeyInput("not a key") == nil {
		t.Error("garbage ssh key accepted, want rejection")
	}
	multiline := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIKq7 first@host\nnot a key"
	if err := validateSSHKeyInput(multiline); err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("bad second SSH key line error = %v, want line 2 rejection", err)
	}
	if validateGroupListInput("sudo, docker") != nil {
		t.Error("valid group list rejected")
	}
	if validateGroupListInput("Bad Group") == nil {
		t.Error("invalid group list accepted")
	}
	if err := validateTargetRefInput("ghcr.io/frostyard/snow:stable"); err != nil {
		t.Errorf("valid target ref rejected: %v", err)
	}
	if validateTargetRefInput("ghcr.io/frostyard/snow: bad") == nil {
		t.Error("target ref with whitespace accepted")
	}
	v := validateTimezoneInput("/usr/share/zoneinfo")
	if err := v("America/Chicago"); err != nil {
		t.Errorf("existing timezone rejected: %v", err)
	}
	for _, bad := range []string{"America/Nowhere", "Europe", "leapseconds"} {
		if v(bad) == nil {
			t.Errorf("non-zone %q accepted", bad)
		}
	}
	if v("") != nil {
		t.Error("empty timezone must be accepted (optional field)")
	}
}

func TestRenderIssues(t *testing.T) {
	if renderIssues(nil) != "" {
		t.Error("no issues must render empty")
	}
	out := renderIssues([]recipe.Issue{{Code: "enum", Field: "target.filesystem", Message: "bad"}})
	if !strings.Contains(out, "target.filesystem") || !strings.Contains(out, "wizard bug") {
		t.Errorf("issue rendering missing detail: %q", out)
	}
}

func TestUserFormPreselectsCatalogDefaultGroups(t *testing.T) {
	w := &wizard{}
	w.c.entry = CatalogEntry{Name: "desk", DefaultGroups: []string{"sudo", "video", "input"}}
	_ = w.userForm()
	if len(w.c.groups) != 3 || w.c.groups[2] != "input" {
		t.Fatalf("groups not preselected from the catalog entry: %v", w.c.groups)
	}
	// Must be a copy: the wizard mutates the bound slice, the catalog
	// entry must stay pristine for a rebuilt form or another install.
	w.c.groups[0] = "mutated"
	if w.c.entry.DefaultGroups[0] != "sudo" {
		t.Fatal("wizard selection aliases the catalog entry's DefaultGroups slice")
	}
	// Re-entry keeps the user's changes (userInitialized marker).
	w.c.groups = []string{"docker"}
	_ = w.userForm()
	if len(w.c.groups) != 1 || w.c.groups[0] != "docker" {
		t.Fatalf("rebuilding the form must not reset the user's selection: %v", w.c.groups)
	}
}

func TestUserFormFallbackGroupsWithoutCatalogDefaults(t *testing.T) {
	w := &wizard{}
	w.c.entry = CatalogEntry{Name: "plain"}
	_ = w.userForm()
	if len(w.c.groups) != 1 || w.c.groups[0] != "sudo" {
		t.Fatalf("entries without default_groups must fall back to [sudo]: %v", w.c.groups)
	}
}

func TestGroupOptionsCoverAllBuiltinDefaults(t *testing.T) {
	// huh's MultiSelect silently drops selected values it has no option
	// for, so every group any builtin entry preselects must be offered.
	offered := map[string]bool{}
	for _, o := range groupOptionValues() {
		offered[o] = true
	}
	for _, e := range builtinCatalog() {
		for _, g := range e.DefaultGroups {
			if !offered[g] {
				t.Errorf("entry %q preselects %q, which the group form does not offer", e.Name, g)
			}
		}
	}
}

// pumpKeys feeds key messages through the page model the way bubbletea would,
// executing every returned command (including batches/sequences) and feeding
// the resulting messages back, until no commands remain.
func pumpKeys(t *testing.T, m *wizardPageModel, keys ...tea.Msg) {
	t.Helper()
	var queue []tea.Msg
	queue = append(queue, runCmd(m.Init()))
	for _, k := range keys {
		queue = append(queue, k)
		for len(queue) > 0 {
			msg := queue[0]
			queue = queue[1:]
			switch v := msg.(type) {
			case nil, tea.QuitMsg:
				continue
			case tea.BatchMsg:
				for _, c := range v {
					if c != nil {
						queue = append(queue, runCmd(c))
					}
				}
				continue
			}
			_, cmd := m.Update(msg)
			if cmd != nil {
				queue = append(queue, runCmd(cmd))
			}
		}
	}
}

// runCmd runs a command, dropping timers (cursor blink) that would block.
func runCmd(c tea.Cmd) tea.Msg {
	if c == nil {
		return nil
	}
	ch := make(chan tea.Msg, 1)
	go func() { ch <- c() }()
	select {
	case msg := <-ch:
		return msg
	case <-time.After(50 * time.Millisecond):
		return nil
	}
}

func typeKeys(s string) []tea.Msg {
	var out []tea.Msg
	for _, r := range s {
		out = append(out, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	return out
}

func newPageModel(w *wizard, f *huh.Form) *wizardPageModel {
	return &wizardPageModel{form: f, backward: &w.backward}
}

var (
	keyEnter    = tea.KeyMsg{Type: tea.KeyEnter}
	keyShiftTab = tea.KeyMsg{Type: tea.KeyShiftTab}
)

func seq(parts ...[]tea.Msg) []tea.Msg {
	var out []tea.Msg
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func one(m tea.Msg) []tea.Msg { return []tea.Msg{m} }

func TestUserFormShiftTabAfterPasswordMismatchWalksBack(t *testing.T) {
	w := &wizard{c: wizardChoices{entry: bootcEntry()}}
	m := newPageModel(w, w.userForm())
	pumpKeys(t, m, seq(
		one(keyEnter),                                 // Create a user account? Yes
		typeKeys("e2e"), one(keyEnter), one(keyEnter), // username, skip full name
		typeKeys("first-pw"), one(keyEnter),
		typeKeys("other-pw"), one(keyEnter), // mismatch: stays on Confirm
	)...)
	if got := focusedValue(m); got != "other-pw" {
		t.Fatalf("after mismatch focused field holds %q, want the confirmation", got)
	}
	// Back through the password, full name and username to the create-user
	// question: each Shift-Tab must move despite the stale mismatch error.
	for _, want := range []string{"first-pw", "", "e2e"} {
		pumpKeys(t, m, keyShiftTab)
		if got := focusedValue(m); got != want {
			t.Fatalf("Shift-Tab focus holds %q, want %q", got, want)
		}
	}
	pumpKeys(t, m, keyShiftTab)
	if m.back {
		t.Fatal("left the page early; the create-user question should be focused")
	}
	if _, ok := m.form.GetFocusedField().(*huh.Confirm); !ok {
		t.Fatalf("focused %T, want the create-user Confirm", m.form.GetFocusedField())
	}
	pumpKeys(t, m, keyShiftTab)
	if !m.back {
		t.Fatal("Shift-Tab on the first field did not request the previous page")
	}
}

func TestUserFormMismatchStillBlocksForwardAfterGoingBack(t *testing.T) {
	w := &wizard{c: wizardChoices{entry: bootcEntry()}}
	m := newPageModel(w, w.userForm())
	pumpKeys(t, m, seq(
		one(keyEnter),
		typeKeys("e2e"), one(keyEnter), one(keyEnter),
		typeKeys("first-pw"), one(keyEnter),
		typeKeys("other-pw"), one(keyEnter),
		one(keyShiftTab), one(keyShiftTab), one(keyShiftTab), one(keyShiftTab), // back to Create
		one(keyEnter), one(keyEnter), one(keyEnter), one(keyEnter), // forward to Confirm
	)...)
	if got := focusedValue(m); got != "other-pw" {
		t.Fatalf("forward walk focus holds %q, want the stale confirmation", got)
	}
	// Enter on the mismatched confirmation must not advance or complete.
	pumpKeys(t, m, keyEnter)
	if got := focusedValue(m); got != "other-pw" {
		t.Fatalf("Enter advanced past a mismatch; focus holds %q", got)
	}
	if m.form.State != huh.StateNormal {
		t.Fatalf("form state = %v after mismatched Enter, want normal", m.form.State)
	}
}

func TestUserFormCorrectingMismatchedPasswordCompletes(t *testing.T) {
	w := &wizard{c: wizardChoices{entry: bootcEntry()}}
	m := newPageModel(w, w.userForm())
	pumpKeys(t, m, seq(
		one(keyEnter),
		typeKeys("e2e"), one(keyEnter), one(keyEnter),
		typeKeys("typo-pw"), one(keyEnter),
		typeKeys("good-pw"), one(keyEnter), // mismatch: refused
	)...)
	if m.form.State != huh.StateNormal || focusedValue(m) != "good-pw" {
		t.Fatalf("mismatch was not refused: state=%v focus=%q", m.form.State, focusedValue(m))
	}
	if !strings.Contains(m.View(), "passwords do not match") {
		t.Fatal("mismatch error not shown")
	}
	pumpKeys(t, m, keyShiftTab)
	if m.back || focusedValue(m) != "typo-pw" {
		t.Fatalf("Shift-Tab did not return to Password: back=%v focus=%q", m.back, focusedValue(m))
	}
	// Replace the typo (ctrl+u clears the line), then re-confirm.
	pumpKeys(t, m, seq(
		one(tea.KeyMsg{Type: tea.KeyCtrlU}), typeKeys("good-pw"), one(keyEnter),
		one(tea.KeyMsg{Type: tea.KeyCtrlU}), typeKeys("good-pw"), one(keyEnter),
		one(keyEnter), // groups multi-select
		one(keyEnter), // additional groups
		one(keyEnter), // SSH key text: last field submits
	)...)
	if m.form.State != huh.StateCompleted {
		t.Fatalf("form state = %v, want completed; view:\n%s", m.form.State, m.View())
	}
	if w.c.password != "good-pw" {
		t.Fatalf("collected password = %q, want the corrected one", w.c.password)
	}
}

func TestSecurityFormPassphraseExplainsStartupKeyboard(t *testing.T) {
	const hint = "Use a passphrase you can type with the US keyboard layout used at startup."
	for _, mode := range []string{"none", "tpm2-luks", "luks-passphrase", "tpm2-luks-passphrase"} {
		t.Run(mode, func(t *testing.T) {
			w := &wizard{
				opts: WizardOpts{Machine: recipe.Env{TPM: true, SecureBoot: true}},
				c:    wizardChoices{entry: bootcEntry(), encryption: mode},
			}
			m := newPageModel(w, w.securityForm())
			pumpKeys(t, m, tea.WindowSizeMsg{Width: 80, Height: 24}, keyEnter)
			view := ansi.Strip(m.View())
			want := mode == "luks-passphrase" || mode == "tpm2-luks-passphrase"
			if strings.Contains(view, hint) != want {
				t.Fatalf("startup keyboard hint: want visible=%v after choosing %s; screen:\n%s", want, mode, view)
			}
			if want && !strings.Contains(view, "Encryption passphrase") {
				t.Error("hint is not shown with the passphrase field")
			}
		})
	}
}

func TestSecurityFormPassphraseMismatchAllowsBack(t *testing.T) {
	w := &wizard{c: wizardChoices{entry: bootcEntry(), encryption: "luks-passphrase"}}
	m := newPageModel(w, w.securityForm())
	pumpKeys(t, m, seq(
		one(keyEnter), // accept luks-passphrase
		typeKeys("first-ph"), one(keyEnter),
		typeKeys("other-ph"), one(keyEnter), // mismatch
		one(keyShiftTab), // to passphrase
	)...)
	if got := focusedValue(m); got != "first-ph" {
		t.Fatalf("focus holds %q, want the first passphrase", got)
	}
	pumpKeys(t, m, keyShiftTab) // back to the encryption select
	if _, ok := m.form.GetFocusedField().(*huh.Select[string]); !ok {
		t.Fatalf("focused %T, want the encryption select", m.form.GetFocusedField())
	}
	pumpKeys(t, m, seq(one(keyEnter), one(keyEnter))...)
	pumpKeys(t, m, keyEnter) // mismatch still blocks
	if m.form.State != huh.StateNormal {
		t.Fatal("mismatched passphrase confirmation was accepted")
	}
}

func TestMOKFormRejectsNonASCIIPasswordOnField(t *testing.T) {
	w := &wizard{
		opts: WizardOpts{Machine: recipe.Env{SecureBoot: true}},
		c:    wizardChoices{entry: bootcEntry(), encryption: "none"},
	}
	m := newPageModel(w, w.securityForm())
	pumpKeys(t, m, seq(
		one(keyEnter), // encryption none
		one(keyEnter), // MOK enroll
		typeKeys("pässwörd"), one(keyEnter),
	)...)
	if m.form.State != huh.StateNormal || focusedValue(m) != "pässwörd" {
		t.Fatal("non-ASCII password did not keep focus on the MOK password field")
	}
	if !strings.Contains(m.View(), "printable ASCII characters only") {
		t.Fatal("MOK password field did not show the ASCII error")
	}
	pumpKeys(t, m, seq(
		one(tea.KeyMsg{Type: tea.KeyCtrlU}), typeKeys("good-mok"), one(keyEnter),
		typeKeys("good-mok"), one(keyEnter),
	)...)
	if m.form.State != huh.StateCompleted || w.c.mokPassword != "good-mok" {
		t.Fatal("corrected ASCII password did not complete the security page")
	}
}

func TestMOKFormPasswordMismatchAllowsBack(t *testing.T) {
	w := &wizard{
		opts: WizardOpts{Machine: recipe.Env{SecureBoot: true}},
		c:    wizardChoices{entry: bootcEntry(), encryption: "none"},
	}
	m := newPageModel(w, w.securityForm())
	pumpKeys(t, m, seq(
		one(keyEnter), // encryption none
		one(keyEnter), // MOK enroll
		typeKeys("first-mok"), one(keyEnter),
		typeKeys("other-mok"), one(keyEnter), // mismatch
		one(keyShiftTab),
	)...)
	if got := focusedValue(m); got != "first-mok" {
		t.Fatalf("focus holds %q, want the first MOK password", got)
	}
	pumpKeys(t, m, keyShiftTab)
	if _, ok := m.form.GetFocusedField().(*huh.Select[string]); !ok {
		t.Fatalf("focused %T, want the MOK select", m.form.GetFocusedField())
	}
}

func focusedValue(m *wizardPageModel) string {
	f := m.form.GetFocusedField()
	if f == nil {
		return ""
	}
	v, _ := f.GetValue().(string)
	return v
}

func TestValidateTypedDisk(t *testing.T) {
	for _, tc := range []struct {
		name, disk, typed string
		wantError         bool
	}{
		{name: "exact", disk: "/dev/nvme0n1", typed: "/dev/nvme0n1"},
		{name: "empty", disk: "/dev/nvme0n1", wantError: true},
		{name: "prefix", disk: "/dev/nvme0n1", typed: "/dev/nvme0n", wantError: true},
		{name: "partition", disk: "/dev/nvme0n1", typed: "/dev/nvme0n1p1", wantError: true},
		{name: "trailing space", disk: "/dev/nvme0n1", typed: "/dev/nvme0n1 ", wantError: true},
		{name: "case", disk: "/dev/nvme0n1", typed: "/dev/NVME0N1", wantError: true},
		{name: "other disk", disk: "/dev/nvme0n1", typed: "/dev/sda", wantError: true},
		{name: "empty disk accepts empty"},
		{name: "empty disk refuses nonempty", typed: "x", wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateTypedDisk(tc.disk)(tc.typed)
			if tc.wantError {
				if err == nil || !strings.Contains(err.Error(), "type "+tc.disk+" exactly") {
					t.Fatalf("validation error = %v, want exact disk refusal", err)
				}
			} else if err != nil {
				t.Fatalf("exact disk rejected: %v", err)
			}
		})
	}
}

func TestConfirmFormRefusesAWrongDisk(t *testing.T) {
	w := &wizard{}
	w.c.disk = "/dev/vda"
	m := newPageModel(w, w.confirmForm())
	pumpKeys(t, m, seq(typeKeys("/dev/sda"), one(keyEnter))...)
	if m.form.State != huh.StateNormal || focusedValue(m) != "/dev/sda" {
		t.Fatalf("wrong disk was not refused: state=%v focus=%q", m.form.State, focusedValue(m))
	}
	if !strings.Contains(m.View(), "type /dev/vda exactly") {
		t.Fatal("typed confirmation error not shown")
	}
	pumpKeys(t, m, seq(one(tea.KeyMsg{Type: tea.KeyCtrlU}), typeKeys("/dev/vda"), one(keyEnter))...)
	if m.form.State != huh.StateCompleted {
		t.Fatalf("exact disk did not complete form: state=%v; view:\n%s", m.form.State, m.View())
	}
}
