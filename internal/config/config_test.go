package config

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestConfigLoadYAML(t *testing.T) {
	yamlContent := `
mute:
  - "Crypto Announcements"
  - "120363311130744191@g.us"
  - "+1-800-555-0199"

pin:
  - "Alice Smith"
  - "Weekend Hikers"
  - "919876543210@s.whatsapp.net"
`
	tmpDir := t.TempDir()
	cfgFile := filepath.Join(tmpDir, "watui.yaml")
	if err := os.WriteFile(cfgFile, []byte(yamlContent), 0644); err != nil {
		t.Fatalf("Failed to write temp config: %v", err)
	}

	cfg, err := Load(cfgFile)
	if err != nil {
		t.Fatalf("Failed to load config: %v", err)
	}

	if len(cfg.GetMuted()) != 3 {
		t.Errorf("Expected 3 muted items, got %d", len(cfg.GetMuted()))
	}
	if len(cfg.GetPinned()) != 3 {
		t.Errorf("Expected 3 pinned items, got %d", len(cfg.GetPinned()))
	}

	// Test Mute matching with JID (both with and without @g.us)
	if !cfg.IsMuted("120363311130744191@g.us", "Some Group") {
		t.Errorf("Expected JID with server to be muted")
	}
	if !cfg.IsMuted("120363311130744191", "Some Group") {
		t.Errorf("Expected JID without server to match rule with server")
	}
	if !cfg.IsMuted("random@s.whatsapp.net", "VIP Crypto Announcements Official") {
		t.Errorf("Expected chat name substring match to be muted")
	}
	if !cfg.IsMuted("18005550199@s.whatsapp.net", "Spam Caller") {
		t.Errorf("Expected phone number to be muted")
	}
	if cfg.IsMuted("999@s.whatsapp.net", "Family Member") {
		t.Errorf("Unexpected mute on regular contact")
	}

	// Test Pin matching with JID
	if !cfg.IsPinned("111@s.whatsapp.net", "Alice Smith") {
		t.Errorf("Expected Alice Smith to be pinned")
	}
	if !cfg.IsPinned("1203639999@g.us", "Weekend Hikers") {
		t.Errorf("Expected Weekend Hikers to be pinned")
	}
	if !cfg.IsPinned("919876543210@s.whatsapp.net") {
		t.Errorf("Expected JID pin to match exact JID")
	}
	if !cfg.IsPinned("919876543210:2@s.whatsapp.net") {
		t.Errorf("Expected JID pin to match device JID")
	}
	if !cfg.IsPinned("+91 98765 43210") {
		t.Errorf("Expected JID pin to match formatted phone number")
	}
	if cfg.IsPinned("222@s.whatsapp.net", "Bob Jones") {
		t.Errorf("Unexpected pin on Bob Jones")
	}
}

func TestConfigLoadJSON(t *testing.T) {
	jsonContent := `{
		"muted": ["Spam Bot", "9998887777"],
		"pinned": ["Work Group"]
	}`
	tmpDir := t.TempDir()
	cfgFile := filepath.Join(tmpDir, "watui.json")
	if err := os.WriteFile(cfgFile, []byte(jsonContent), 0644); err != nil {
		t.Fatalf("Failed to write temp json config: %v", err)
	}

	cfg, err := Load(cfgFile)
	if err != nil {
		t.Fatalf("Failed to load json config: %v", err)
	}

	if !cfg.IsMuted("9998887777@s.whatsapp.net") {
		t.Errorf("Expected phone number to be muted from JSON")
	}
	if !cfg.IsPinned("some_jid@g.us", "Work Group") {
		t.Errorf("Expected Work Group to be pinned from JSON")
	}
}

func TestConfigLoadMissingDefault(t *testing.T) {
	// Loading with empty string when no default file exists should return empty config without error
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Expected nil error for empty default, got: %v", err)
	}
	if cfg == nil {
		t.Fatalf("Expected non-nil config")
	}
	if len(cfg.GetMuted()) != 0 || len(cfg.GetPinned()) != 0 {
		t.Errorf("Expected empty rules")
	}
}

func TestPreviewConfig(t *testing.T) {
	yamlContent := `
preview:
  image: "feh -."
  video: "vlc"
  audio: "custom-audio-player"
  sticker: "custom-sticker-cmd"
  document: "zathura"
  extensions:
    pdf: "sioyek"
    txt: "nvim"
  log: "less"
`
	tmpDir := t.TempDir()
	cfgFile := filepath.Join(tmpDir, "watui.yaml")
	if err := os.WriteFile(cfgFile, []byte(yamlContent), 0644); err != nil {
		t.Fatalf("Failed to write temp config: %v", err)
	}

	cfg, err := Load(cfgFile)
	if err != nil {
		t.Fatalf("Failed to load config: %v", err)
	}

	if cfg.GetPreviewCommand("image") != "feh -." {
		t.Errorf("Expected feh -., got %s", cfg.GetPreviewCommand("image"))
	}
	if cfg.GetPreviewCommand("video") != "vlc" {
		t.Errorf("Expected vlc, got %s", cfg.GetPreviewCommand("video"))
	}
	if cfg.GetPreviewCommand("audio") != "custom-audio-player" {
		t.Errorf("Expected custom-audio-player, got %s", cfg.GetPreviewCommand("audio"))
	}
	if cfg.GetPreviewCommand("sticker") != "custom-sticker-cmd" {
		t.Errorf("Expected custom-sticker-cmd, got %s", cfg.GetPreviewCommand("sticker"))
	}
	if cfg.GetPreviewCommand("document") != "zathura" {
		t.Errorf("Expected zathura, got %s", cfg.GetPreviewCommand("document"))
	}

	// Test per-extension command resolution
	if cfg.GetPreviewCommandForFile("/tmp/report.pdf", "document") != "sioyek" {
		t.Errorf("Expected sioyek for .pdf, got %s", cfg.GetPreviewCommandForFile("/tmp/report.pdf", "document"))
	}
	if cfg.GetPreviewCommandForFile("notes.txt", "document") != "nvim" {
		t.Errorf("Expected nvim for .txt, got %s", cfg.GetPreviewCommandForFile("notes.txt", "document"))
	}
	if cfg.GetPreviewCommandForFile("server.log", "document") != "less" {
		t.Errorf("Expected less for .log, got %s", cfg.GetPreviewCommandForFile("server.log", "document"))
	}
	// Fallback to document command for unconfigured extensions
	if cfg.GetPreviewCommandForFile("presentation.pptx", "document") != "zathura" {
		t.Errorf("Expected zathura for .pptx fallback, got %s", cfg.GetPreviewCommandForFile("presentation.pptx", "document"))
	}

	// Test default commands on empty config (should return OS default opener)
	emptyCfg := &Config{}
	expectedDefault := DefaultOpenCommand()
	for _, msgType := range []string{"image", "video", "audio", "sticker", "document", "other"} {
		if emptyCfg.GetPreviewCommand(msgType) != expectedDefault {
			t.Errorf("Expected default %s for %s, got %s", expectedDefault, msgType, emptyCfg.GetPreviewCommand(msgType))
		}
	}
	if emptyCfg.GetFilePickerCommand() != "" {
		t.Errorf("Expected empty default file picker command, got %s", emptyCfg.GetFilePickerCommand())
	}
	if emptyCfg.GetDownloadDir() != "" {
		t.Errorf("Expected empty default download dir, got %s", emptyCfg.GetDownloadDir())
	}
	if emptyCfg.GetDeviceName() != "WA-TUI" {
		t.Errorf("Expected default device name 'WA-TUI', got %q", emptyCfg.GetDeviceName())
	}

	// Test custom file_picker, download_dir, and device_name
	customCfgYAML := `
device_name: "MyCustomTUI"
file_picker: "ranger --choosefile=/tmp/watui_test && cat /tmp/watui_test"
download_dir: "~/Downloads/CustomWatui"
`
	_ = os.WriteFile(filepath.Join(tmpDir, "custom.yaml"), []byte(customCfgYAML), 0644)
	customCfg, err := Load(filepath.Join(tmpDir, "custom.yaml"))
	if err != nil {
		t.Fatalf("Failed to load custom config: %v", err)
	}
	if customCfg.GetFilePickerCommand() != "ranger --choosefile=/tmp/watui_test && cat /tmp/watui_test" {
		t.Errorf("Expected ranger file picker command, got %q", customCfg.GetFilePickerCommand())
	}
	home, _ := os.UserHomeDir()
	expectedDownloadDir := filepath.Join(home, "Downloads/CustomWatui")
	if customCfg.GetDownloadDir() != expectedDownloadDir {
		t.Errorf("Expected %q, got %q", expectedDownloadDir, customCfg.GetDownloadDir())
	}
	if customCfg.GetDeviceName() != "MyCustomTUI" {
		t.Errorf("Expected device name 'MyCustomTUI', got %q", customCfg.GetDeviceName())
	}
}

func TestDefaultDBPath(t *testing.T) {
	path := DefaultDBPath()
	if path == "" {
		t.Fatalf("expected non-empty default db path")
	}

	if runtime.GOOS != "windows" {
		// On Unix (Linux / macOS), the default db path must be in XDG or ~/.local/share
		if !strings.Contains(path, "watui") {
			t.Errorf("expected standard watui path on Unix, got %s", path)
		}
	}
}

func TestExampleConfigIsUnconfigured(t *testing.T) {
	examplePath := filepath.Join("..", "..", "watui.example.yaml")
	cfg, err := Load(examplePath)
	if err != nil {
		t.Fatalf("Failed to load watui.example.yaml: %v", err)
	}
	if len(cfg.GetPinned()) != 0 {
		t.Errorf("watui.example.yaml must have 0 pinned items by default, got %v", cfg.GetPinned())
	}
	if len(cfg.GetHidden()) != 0 {
		t.Errorf("watui.example.yaml must have 0 hidden items by default, got %v", cfg.GetHidden())
	}
	if len(cfg.GetMuted()) != 0 {
		t.Errorf("watui.example.yaml must have 0 muted items by default, got %v", cfg.GetMuted())
	}
	if cfg.GetDBPath() != "" {
		t.Errorf("watui.example.yaml must have empty db path by default, got %q", cfg.GetDBPath())
	}
}

func TestConfigDBDirAndDBPath(t *testing.T) {
	tmpDir := t.TempDir()

	// 1. Test db_dir option
	cfgYAML1 := `
db_dir: "/var/watui/data"
`
	f1 := filepath.Join(tmpDir, "cfg1.yaml")
	_ = os.WriteFile(f1, []byte(cfgYAML1), 0644)
	c1, err := Load(f1)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	expected1 := filepath.Join("/var/watui/data", "watui.db")
	if c1.GetDBPath() != expected1 {
		t.Errorf("Expected %s, got %s", expected1, c1.GetDBPath())
	}

	// 2. Test db_path option
	cfgYAML2 := `
db_path: "/custom/path/my_session.db"
`
	f2 := filepath.Join(tmpDir, "cfg2.yaml")
	_ = os.WriteFile(f2, []byte(cfgYAML2), 0644)
	c2, err := Load(f2)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	expected2 := filepath.Clean("/custom/path/my_session.db")
	if c2.GetDBPath() != expected2 {
		t.Errorf("Expected %s, got %s", expected2, c2.GetDBPath())
	}

	// 3. Test db pointing to directory
	dataDir := filepath.Join(tmpDir, "mysessiondir")
	_ = os.MkdirAll(dataDir, 0700)
	cfgYAML3 := "db: " + dataDir + "\n"
	f3 := filepath.Join(tmpDir, "cfg3.yaml")
	_ = os.WriteFile(f3, []byte(cfgYAML3), 0644)
	c3, err := Load(f3)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	expected3 := filepath.Join(dataDir, "watui.db")
	if c3.GetDBPath() != expected3 {
		t.Errorf("Expected %s, got %s", expected3, c3.GetDBPath())
	}
}

func TestConfigFileChaining(t *testing.T) {
	tmpDir := t.TempDir()

	// Base config with common settings
	baseYAML := `
device_name: "BaseDevice"
pin:
  - "Alice"
db_dir: "/base/db"
`
	basePath := filepath.Join(tmpDir, "base.yaml")
	_ = os.WriteFile(basePath, []byte(baseYAML), 0644)

	// Child config that includes base.yaml and overrides device_name
	childYAML := "config_file: " + basePath + `
device_name: "ChildDevice"
mute:
  - "Bob"
`
	childPath := filepath.Join(tmpDir, "child.yaml")
	_ = os.WriteFile(childPath, []byte(childYAML), 0644)

	loaded, err := Load(childPath)
	if err != nil {
		t.Fatalf("Failed to load chained config: %v", err)
	}

	if loaded.GetDeviceName() != "ChildDevice" {
		t.Errorf("Expected ChildDevice, got %q", loaded.GetDeviceName())
	}
	if len(loaded.GetPinned()) != 1 || loaded.GetPinned()[0] != "Alice" {
		t.Errorf("Expected inherited pin 'Alice', got %v", loaded.GetPinned())
	}
	if len(loaded.GetMuted()) != 1 || loaded.GetMuted()[0] != "Bob" {
		t.Errorf("Expected child mute 'Bob', got %v", loaded.GetMuted())
	}
	if loaded.GetDBPath() != filepath.Join("/base/db", "watui.db") {
		t.Errorf("Expected inherited db_dir, got %s", loaded.GetDBPath())
	}
}

func TestResolveDBPath(t *testing.T) {
	tmpDir := t.TempDir()

	// 1. Directory with trailing slash
	p1 := ResolveDBPath("/tmp/some_dir/")
	if !strings.HasSuffix(p1, "watui.db") {
		t.Errorf("Expected trailing slash to resolve to watui.db, got %s", p1)
	}

	// 2. Existing directory
	p2 := ResolveDBPath(tmpDir)
	if p2 != filepath.Join(tmpDir, "watui.db") {
		t.Errorf("Expected existing dir to resolve to watui.db, got %s", p2)
	}

	// 3. File path
	p3 := ResolveDBPath("/tmp/custom.db")
	if p3 != filepath.Clean("/tmp/custom.db") {
		t.Errorf("Expected direct file path, got %s", p3)
	}

	// 4. Relative .local/ path
	home, _ := os.UserHomeDir()
	p4 := ResolveDBPath(".local/share/watui/watui.db")
	if home != "" && !strings.HasPrefix(p4, home) {
		t.Errorf("Expected .local/ to expand to home dir %s, got %s", home, p4)
	}

	// 5. Relative file path is made absolute
	p5 := ResolveDBPath("custom_local.db")
	if !filepath.IsAbs(p5) {
		t.Errorf("Expected relative path to be resolved as absolute, got %s", p5)
	}
}

func TestDaemonConfig(t *testing.T) {
	tmpDir := t.TempDir()

	// Default when empty: logging is false
	emptyCfg, _ := Load("")
	if emptyCfg.IsDaemonLogEnabled() {
		t.Errorf("Expected daemon logging false by default")
	}

	yamlContent := `
daemon:
  log: true
  log_path: "/var/log/watui/daemon.log"
`
	f := filepath.Join(tmpDir, "daemon_cfg.yaml")
	_ = os.WriteFile(f, []byte(yamlContent), 0644)

	cfg, err := Load(f)
	if err != nil {
		t.Fatalf("Failed to load config: %v", err)
	}
	if !cfg.IsDaemonLogEnabled() {
		t.Errorf("Expected daemon logging true")
	}
	if cfg.ResolveDaemonLogPath("") != "/var/log/watui/daemon.log" {
		t.Errorf("Expected custom log path, got %s", cfg.ResolveDaemonLogPath(""))
	}
}

func TestResolveSoundPath(t *testing.T) {
	tmpDir := t.TempDir()
	assetsDir := filepath.Join(tmpDir, "assets")
	_ = os.MkdirAll(assetsDir, 0755)

	soundFile := filepath.Join(assetsDir, "default.mp3")
	_ = os.WriteFile(soundFile, []byte("fake mp3"), 0644)

	cfg := &Config{
		SourcePath: filepath.Join(tmpDir, "watui.yaml"),
	}
	resolved := cfg.ResolveSoundPath()
	if resolved != soundFile {
		t.Errorf("Expected %s, got %s", soundFile, resolved)
	}
}

func TestMatchTargetWildcardAndRegex(t *testing.T) {
	// 1. Wildcard / Glob matches
	if !MatchTarget("*@newsletter", "120363143242@newsletter") {
		t.Errorf("Expected '*@newsletter' to match channel JID")
	}
	if MatchTarget("*@newsletter", "919876543210@s.whatsapp.net") {
		t.Errorf("'*@newsletter' should NOT match normal user JID")
	}
	if !MatchTarget("*@broadcast", "status@broadcast") {
		t.Errorf("Expected '*@broadcast' to match status@broadcast")
	}
	if !MatchTarget("status@*", "status@broadcast") {
		t.Errorf("Expected 'status@*' to match status@broadcast")
	}
	if !MatchTarget("status@broadcast", "status@broadcast") {
		t.Errorf("Expected exact 'status@broadcast' to match")
	}

	// 2. Direct @suffix match
	if !MatchTarget("@newsletter", "120363143242@newsletter") {
		t.Errorf("Expected '@newsletter' suffix to match")
	}
	if !MatchTarget("@broadcast", "status@broadcast") {
		t.Errorf("Expected '@broadcast' suffix to match")
	}

	// 3. Regular Expression matches
	if !MatchTarget(".*@newsletter", "120363143242@newsletter") {
		t.Errorf("Expected '.*@newsletter' regex to match")
	}
	if !MatchTarget("^status@broadcast$", "status@broadcast") {
		t.Errorf("Expected '^status@broadcast$' regex to match")
	}
	if !MatchTarget("/^120363.*@newsletter$/", "120363143242@newsletter") {
		t.Errorf("Expected slashed regex to match")
	}

	// 4. Config IsMuted integration
	cfg := &Config{
		Mute: []string{"*@newsletter", "status@broadcast"},
	}
	if !cfg.IsMuted("120363143242@newsletter", "BBC News") {
		t.Errorf("Expected channel to be muted by config")
	}
	if !cfg.IsMuted("status@broadcast", "Status") {
		t.Errorf("Expected status@broadcast to be muted by config")
	}
	if cfg.IsMuted("919876543210@s.whatsapp.net", "Best Friend") {
		t.Errorf("Expected friend to NOT be muted by config")
	}
}

func TestChatHistoryConfig(t *testing.T) {
	// Test defaults
	emptyCfg := &Config{}
	if emptyCfg.IsHistoryPersistEnabled() {
		t.Errorf("Expected history persist to be disabled by default")
	}
	if emptyCfg.GetCycleMsgCountPerChat() != 30 {
		t.Errorf("Expected default cycle msg count to be 30, got %d", emptyCfg.GetCycleMsgCountPerChat())
	}
	if emptyCfg.IsAlwaysLoadHistoryEnabled() {
		t.Errorf("Expected always load history to be false by default")
	}

	// Test kebab-case YAML
	kebabYAML := `
persist-chat-history: true
cycle-msg-count-per-chat: 25
always-load-history: true
`
	tmpDir := t.TempDir()
	cfgFile := filepath.Join(tmpDir, "kebab.yaml")
	if err := os.WriteFile(cfgFile, []byte(kebabYAML), 0644); err != nil {
		t.Fatalf("Failed to write kebab config: %v", err)
	}

	cfg, err := Load(cfgFile)
	if err != nil {
		t.Fatalf("Failed to load kebab config: %v", err)
	}
	if !cfg.IsHistoryPersistEnabled() {
		t.Errorf("Expected history persist enabled for kebab config")
	}
	if cfg.GetCycleMsgCountPerChat() != 25 {
		t.Errorf("Expected cycle count 25, got %d", cfg.GetCycleMsgCountPerChat())
	}
	if !cfg.IsAlwaysLoadHistoryEnabled() {
		t.Errorf("Expected always load history enabled for kebab config")
	}

	// Test snake_case YAML
	snakeYAML := `
persist_chat_history: true
cycle_msg_count_per_chat: 50
always_load_history: false
`
	cfgFileSnake := filepath.Join(tmpDir, "snake.yaml")
	if err := os.WriteFile(cfgFileSnake, []byte(snakeYAML), 0644); err != nil {
		t.Fatalf("Failed to write snake config: %v", err)
	}

	cfgSnake, err := Load(cfgFileSnake)
	if err != nil {
		t.Fatalf("Failed to load snake config: %v", err)
	}
	if !cfgSnake.IsHistoryPersistEnabled() {
		t.Errorf("Expected history persist enabled for snake config")
	}
	if cfgSnake.GetCycleMsgCountPerChat() != 50 {
		t.Errorf("Expected cycle count 50, got %d", cfgSnake.GetCycleMsgCountPerChat())
	}
	if cfgSnake.IsAlwaysLoadHistoryEnabled() {
		t.Errorf("Expected always load history disabled for snake config")
	}

	// Test nested history block
	nestedYAML := `
history:
  persist: true
  cycle_count: 15
  always_load: true
`
	cfgFileNested := filepath.Join(tmpDir, "nested.yaml")
	if err := os.WriteFile(cfgFileNested, []byte(nestedYAML), 0644); err != nil {
		t.Fatalf("Failed to write nested config: %v", err)
	}

	cfgNested, err := Load(cfgFileNested)
	if err != nil {
		t.Fatalf("Failed to load nested config: %v", err)
	}
	if !cfgNested.IsHistoryPersistEnabled() {
		t.Errorf("Expected history persist enabled for nested config")
	}
	if cfgNested.GetCycleMsgCountPerChat() != 15 {
		t.Errorf("Expected cycle count 15, got %d", cfgNested.GetCycleMsgCountPerChat())
	}
	if !cfgNested.IsAlwaysLoadHistoryEnabled() {
		t.Errorf("Expected always load history enabled for nested config")
	}
}

func TestDisableReactionsConfig(t *testing.T) {
	// Default: false
	cfgDefault := &Config{}
	if cfgDefault.IsReactionsDisabled() {
		t.Errorf("Expected reactions enabled by default, got disabled")
	}

	// Direct yaml
	tmpDir := t.TempDir()
	yamlContent := `disable_reactions: true`
	cfgFile := filepath.Join(tmpDir, "disable.yaml")
	if err := os.WriteFile(cfgFile, []byte(yamlContent), 0644); err != nil {
		t.Fatalf("Failed to write config: %v", err)
	}
	cfg, err := Load(cfgFile)
	if err != nil {
		t.Fatalf("Failed to load config: %v", err)
	}
	if !cfg.IsReactionsDisabled() {
		t.Errorf("Expected reactions disabled, got enabled")
	}

	// Kebab-case alias
	kebabYAML := `disable-reactions: true`
	cfgFileKebab := filepath.Join(tmpDir, "kebab.yaml")
	if err := os.WriteFile(cfgFileKebab, []byte(kebabYAML), 0644); err != nil {
		t.Fatalf("Failed to write config: %v", err)
	}
	cfgKebab, err := Load(cfgFileKebab)
	if err != nil {
		t.Fatalf("Failed to load config: %v", err)
	}
	if !cfgKebab.IsReactionsDisabled() {
		t.Errorf("Expected reactions disabled for kebab-case, got enabled")
	}

	// show_reactions: false alias
	showYAML := `show_reactions: false`
	cfgFileShow := filepath.Join(tmpDir, "show.yaml")
	if err := os.WriteFile(cfgFileShow, []byte(showYAML), 0644); err != nil {
		t.Fatalf("Failed to write config: %v", err)
	}
	cfgShow, err := Load(cfgFileShow)
	if err != nil {
		t.Fatalf("Failed to load config: %v", err)
	}
	if !cfgShow.IsReactionsDisabled() {
		t.Errorf("Expected reactions disabled for show_reactions: false, got enabled")
	}
}

func TestClipboardPasteConfig(t *testing.T) {
	// 1. Default should be enabled (true)
	var nilCfg *Config
	if !nilCfg.IsClipboardPasteEnabled() {
		t.Errorf("Expected nil config to have clipboard paste enabled by default")
	}
	emptyCfg := &Config{}
	if !emptyCfg.IsClipboardPasteEnabled() {
		t.Errorf("Expected empty config to have clipboard paste enabled by default")
	}

	tmpDir := t.TempDir()

	// 2. Direct YAML clipboard_paste: false
	falseYAML := `clipboard_paste: false`
	cfgFileFalse := filepath.Join(tmpDir, "paste_false.yaml")
	if err := os.WriteFile(cfgFileFalse, []byte(falseYAML), 0644); err != nil {
		t.Fatalf("Failed to write config: %v", err)
	}
	cfgFalse, err := Load(cfgFileFalse)
	if err != nil {
		t.Fatalf("Failed to load config: %v", err)
	}
	if cfgFalse.IsClipboardPasteEnabled() {
		t.Errorf("Expected clipboard paste disabled, got enabled")
	}

	// 3. Kebab-case clipboard-paste: false
	kebabYAML := `clipboard-paste: false`
	cfgFileKebab := filepath.Join(tmpDir, "kebab_paste.yaml")
	if err := os.WriteFile(cfgFileKebab, []byte(kebabYAML), 0644); err != nil {
		t.Fatalf("Failed to write config: %v", err)
	}
	cfgKebab, err := Load(cfgFileKebab)
	if err != nil {
		t.Fatalf("Failed to load config: %v", err)
	}
	if cfgKebab.IsClipboardPasteEnabled() {
		t.Errorf("Expected clipboard paste disabled for kebab-case, got enabled")
	}

	// 4. disable_clipboard_paste: true
	disableYAML := `disable_clipboard_paste: true`
	cfgFileDisable := filepath.Join(tmpDir, "disable_paste.yaml")
	if err := os.WriteFile(cfgFileDisable, []byte(disableYAML), 0644); err != nil {
		t.Fatalf("Failed to write config: %v", err)
	}
	cfgDisable, err := Load(cfgFileDisable)
	if err != nil {
		t.Fatalf("Failed to load config: %v", err)
	}
	if cfgDisable.IsClipboardPasteEnabled() {
		t.Errorf("Expected clipboard paste disabled for disable_clipboard_paste: true, got enabled")
	}
}

func TestExpireMediaConfig(t *testing.T) {
	// 1. Default should be 72 hours
	var defaultCfg *Config
	if defaultCfg.GetExpireMediaHours() != 72 {
		t.Errorf("Expected default 72 hours on nil config, got %d", defaultCfg.GetExpireMediaHours())
	}
	emptyCfg := &Config{}
	if emptyCfg.GetExpireMediaHours() != 72 {
		t.Errorf("Expected default 72 hours on empty config, got %d", emptyCfg.GetExpireMediaHours())
	}

	// 2. Custom value: expire_media: 24
	yamlContent := `expire_media: 24`
	tmpDir := t.TempDir()
	cfgFile := filepath.Join(tmpDir, "custom_expire.yaml")
	if err := os.WriteFile(cfgFile, []byte(yamlContent), 0644); err != nil {
		t.Fatalf("Failed to write temp config: %v", err)
	}
	cfg, err := Load(cfgFile)
	if err != nil {
		t.Fatalf("Failed to load config: %v", err)
	}
	if cfg.GetExpireMediaHours() != 24 {
		t.Errorf("Expected 24 hours, got %d", cfg.GetExpireMediaHours())
	}

	// 3. Disabled: expire_media: 0
	yamlDisabled := `expire_media: 0`
	cfgFileDisabled := filepath.Join(tmpDir, "disabled_expire.yaml")
	if err := os.WriteFile(cfgFileDisabled, []byte(yamlDisabled), 0644); err != nil {
		t.Fatalf("Failed to write temp config: %v", err)
	}
	cfgDis, err := Load(cfgFileDisabled)
	if err != nil {
		t.Fatalf("Failed to load config: %v", err)
	}
	if cfgDis.GetExpireMediaHours() != 0 {
		t.Errorf("Expected 0 hours (disabled), got %d", cfgDis.GetExpireMediaHours())
	}
}

func TestClearOnExitConfig(t *testing.T) {
	// 1. Default should be false
	var defaultCfg *Config
	if defaultCfg.IsClearOnExitEnabled() {
		t.Errorf("Expected default false on nil config, got true")
	}
	emptyCfg := &Config{}
	if emptyCfg.IsClearOnExitEnabled() {
		t.Errorf("Expected default false on empty config, got true")
	}

	// 2. Custom value: clear_on_exit: true
	tmpDir := t.TempDir()
	cfgTrue := filepath.Join(tmpDir, "clear_true.yaml")
	if err := os.WriteFile(cfgTrue, []byte("clear_on_exit: true"), 0644); err != nil {
		t.Fatalf("Failed to write config: %v", err)
	}
	cfg, err := Load(cfgTrue)
	if err != nil {
		t.Fatalf("Failed to load config: %v", err)
	}
	if !cfg.IsClearOnExitEnabled() {
		t.Errorf("Expected clear_on_exit to be true")
	}

	// 3. Custom value: clear_on_exit: false
	cfgFalse := filepath.Join(tmpDir, "clear_false.yaml")
	if err := os.WriteFile(cfgFalse, []byte("clear_on_exit: false"), 0644); err != nil {
		t.Fatalf("Failed to write config: %v", err)
	}
	cfgF, err := Load(cfgFalse)
	if err != nil {
		t.Fatalf("Failed to load config: %v", err)
	}
	if cfgF.IsClearOnExitEnabled() {
		t.Errorf("Expected clear_on_exit to be false")
	}

	// 4. Alias clear_media_on_exit: true
	cfgAlias := filepath.Join(tmpDir, "clear_alias.yaml")
	if err := os.WriteFile(cfgAlias, []byte("clear_media_on_exit: true"), 0644); err != nil {
		t.Fatalf("Failed to write config: %v", err)
	}
	cfgA, err := Load(cfgAlias)
	if err != nil {
		t.Fatalf("Failed to load config: %v", err)
	}
	if !cfgA.IsClearOnExitEnabled() {
		t.Errorf("Expected clear_media_on_exit alias to enable clear on exit")
	}

	// 5. Test mergeConfig with ClearOnExit
	base := &Config{}
	tr := true
	overlay := &Config{ClearOnExit: &tr}
	mergeConfig(base, overlay)
	if !base.IsClearOnExitEnabled() {
		t.Errorf("Expected mergeConfig to apply ClearOnExit")
	}
}

func TestConfigHideAndMuteSeparation(t *testing.T) {
	yamlContent := `
hide:
  - "*@newsletter"
  - "status@broadcast"
  - "Spam Group"
mute:
  - "Noisy Group"
  - "+1-800-555-0199"
`
	tmpDir := t.TempDir()
	cfgFile := filepath.Join(tmpDir, "watui.yaml")
	if err := os.WriteFile(cfgFile, []byte(yamlContent), 0644); err != nil {
		t.Fatalf("Failed to write temp config: %v", err)
	}

	cfg, err := Load(cfgFile)
	if err != nil {
		t.Fatalf("Failed to load config: %v", err)
	}

	if len(cfg.GetHidden()) != 3 {
		t.Errorf("Expected 3 hidden items, got %d: %v", len(cfg.GetHidden()), cfg.GetHidden())
	}
	if len(cfg.GetMuted()) != 2 {
		t.Errorf("Expected 2 muted items, got %d: %v", len(cfg.GetMuted()), cfg.GetMuted())
	}

	// Verify hidden chats
	if !cfg.IsHidden("120363123456@newsletter", "Channel 1") {
		t.Errorf("Expected newsletter to be hidden")
	}
	if cfg.IsMuted("120363123456@newsletter", "Channel 1") {
		t.Errorf("Newsletter should be hidden, not muted")
	}

	// Verify muted chats
	if !cfg.IsMuted("noisy@g.us", "Noisy Group") {
		t.Errorf("Expected Noisy Group to be muted")
	}
	if cfg.IsHidden("noisy@g.us", "Noisy Group") {
		t.Errorf("Noisy Group should be muted, not hidden")
	}
	if !cfg.IsMuted("18005550199@s.whatsapp.net", "Customer Support") {
		t.Errorf("Expected phone number to be muted")
	}
	if cfg.IsHidden("18005550199@s.whatsapp.net", "Customer Support") {
		t.Errorf("Phone number should be muted, not hidden")
	}

	// Verify unaffected chat
	if cfg.IsHidden("normal@s.whatsapp.net", "Alice") || cfg.IsMuted("normal@s.whatsapp.net", "Alice") {
		t.Errorf("Alice should be neither hidden nor muted")
	}
}

func TestAddMuteChat(t *testing.T) {
	tmpDir := t.TempDir()

	// 1. Test uncommenting commented "# mute:"
	commentedYAML := filepath.Join(tmpDir, "commented.yaml")
	err := os.WriteFile(commentedYAML, []byte("# 2. Muted chats / groups\n# mute:\n#   - abc\nhide:\n  - xyz\n"), 0644)
	if err != nil {
		t.Fatalf("write err: %v", err)
	}

	cfg1, err := Load(commentedYAML)
	if err != nil {
		t.Fatalf("load err: %v", err)
	}

	err = cfg1.AddMuteChat("120363430194759319@g.us")
	if err != nil {
		t.Fatalf("AddMuteChat err: %v", err)
	}

	if !cfg1.IsMuted("120363430194759319@g.us", "My Group") {
		t.Errorf("Expected chat to be muted in memory")
	}

	// Reload from file to verify persistence
	reloaded1, err := Load(commentedYAML)
	if err != nil {
		t.Fatalf("reload err: %v", err)
	}
	if !reloaded1.IsMuted("120363430194759319@g.us", "My Group") {
		t.Errorf("Expected chat to be persisted to file")
	}

	// 2. Test adding another chat to existing active "mute:"
	err = reloaded1.AddMuteChat("919876543210@s.whatsapp.net")
	if err != nil {
		t.Fatalf("Add second mute err: %v", err)
	}

	reloaded2, err := Load(commentedYAML)
	if err != nil {
		t.Fatalf("reload2 err: %v", err)
	}
	if !reloaded2.IsMuted("120363430194759319@g.us", "My Group") {
		t.Errorf("Expected first chat to remain muted")
	}
	if !reloaded2.IsMuted("919876543210@s.whatsapp.net", "Bob") {
		t.Errorf("Expected second chat to be muted")
	}

	// 3. Test removing mute chat (toggle off)
	err = reloaded2.RemoveMuteChat("120363430194759319@g.us", "My Group")
	if err != nil {
		t.Fatalf("RemoveMuteChat err: %v", err)
	}

	if reloaded2.IsMuted("120363430194759319@g.us", "My Group") {
		t.Errorf("Expected first chat to be unmuted in memory")
	}
	if !reloaded2.IsMuted("919876543210@s.whatsapp.net", "Bob") {
		t.Errorf("Expected second chat to remain muted in memory")
	}

	reloaded3, err := Load(commentedYAML)
	if err != nil {
		t.Fatalf("reload3 err: %v", err)
	}
	if reloaded3.IsMuted("120363430194759319@g.us", "My Group") {
		t.Errorf("Expected first chat to be unmuted on disk")
	}
	if !reloaded3.IsMuted("919876543210@s.whatsapp.net", "Bob") {
		t.Errorf("Expected second chat to remain muted on disk")
	}
}

func TestAddAndRemovePinChat(t *testing.T) {
	tmpDir := t.TempDir()
	yamlFile := filepath.Join(tmpDir, "pin_test.yaml")
	err := os.WriteFile(yamlFile, []byte("# 1. Pinned chats\n# pin:\n#   - old\ntheme: dark\n"), 0644)
	if err != nil {
		t.Fatalf("write err: %v", err)
	}

	cfg, err := Load(yamlFile)
	if err != nil {
		t.Fatalf("load err: %v", err)
	}

	testJID := "alice@s.whatsapp.net"
	err = cfg.AddPinChat(testJID)
	if err != nil {
		t.Fatalf("AddPinChat err: %v", err)
	}

	if !cfg.IsPinned(testJID, "Alice") {
		t.Errorf("Expected chat to be pinned in memory")
	}

	reloaded, err := Load(yamlFile)
	if err != nil {
		t.Fatalf("reload err: %v", err)
	}
	if !reloaded.IsPinned(testJID, "Alice") {
		t.Errorf("Expected chat to be pinned on disk")
	}

	// Remove pin
	err = reloaded.RemovePinChat(testJID, "Alice")
	if err != nil {
		t.Fatalf("RemovePinChat err: %v", err)
	}
	if reloaded.IsPinned(testJID, "Alice") {
		t.Errorf("Expected chat to be unpinned in memory")
	}

	reloaded2, err := Load(yamlFile)
	if err != nil {
		t.Fatalf("reload2 err: %v", err)
	}
	if reloaded2.IsPinned(testJID, "Alice") {
		t.Errorf("Expected chat to be unpinned on disk")
	}
}

func TestDisplayEmojiConfig(t *testing.T) {
	// Default: icon
	var cfg Config
	if cfg.GetDisplayEmoji() != "icon" {
		t.Errorf("GetDisplayEmoji() = %q; want 'icon'", cfg.GetDisplayEmoji())
	}
	if cfg.IsDisplayEmojiText() {
		t.Errorf("IsDisplayEmojiText() should be false by default")
	}

	// Text mode
	cfg.DisplayEmoji = "text"
	if cfg.GetDisplayEmoji() != "text" {
		t.Errorf("GetDisplayEmoji() = %q; want 'text'", cfg.GetDisplayEmoji())
	}
	if !cfg.IsDisplayEmojiText() {
		t.Errorf("IsDisplayEmojiText() should be true when set to 'text'")
	}

	// Case-insensitive
	cfg.DisplayEmoji = "TEXT"
	if !cfg.IsDisplayEmojiText() {
		t.Errorf("IsDisplayEmojiText() should be true for 'TEXT'")
	}

	// Loading from YAML
	tmpDir := t.TempDir()
	yamlFile := filepath.Join(tmpDir, "config.yaml")
	_ = os.WriteFile(yamlFile, []byte("display_emoji: text\n"), 0644)
	loaded, err := Load(yamlFile)
	if err != nil {
		t.Fatalf("Load err: %v", err)
	}
	if !loaded.IsDisplayEmojiText() {
		t.Errorf("Expected loaded config to have IsDisplayEmojiText true")
	}
}

func assertPureLineEnding(t *testing.T, data []byte, wantCRLF bool) {
	t.Helper()
	if wantCRLF {
		// Every \n must be preceded by \r
		for i, b := range data {
			if b == '\n' && (i == 0 || data[i-1] != '\r') {
				t.Errorf("expected pure CRLF, found bare LF at byte %d in %q", i, string(data))
				return
			}
			if b == '\r' && (i+1 >= len(data) || data[i+1] != '\n') {
				t.Errorf("expected pure CRLF, found bare CR at byte %d in %q", i, string(data))
				return
			}
		}
	} else {
		if bytes.Contains(data, []byte("\r")) {
			t.Errorf("expected pure LF, found CR in %q", string(data))
		}
	}
}

func TestConfigPreservesSequenceIndentation(t *testing.T) {
	cases := []struct {
		name       string
		initial    string
		addID      string
		wantIndent string
	}{
		{
			name:       "zero-space indent pin",
			initial:    "pin:\n- \"alice@s.whatsapp.net\"\n",
			addID:      "bob@s.whatsapp.net",
			wantIndent: "",
		},
		{
			name:       "four-space indent pin",
			initial:    "pin:\n    - \"alice@s.whatsapp.net\"\n",
			addID:      "bob@s.whatsapp.net",
			wantIndent: "    ",
		},
		{
			name:       "indent detected past comment and blank line",
			initial:    "pin:\n\n# existing pins\n    - \"alice@s.whatsapp.net\"\n",
			addID:      "bob@s.whatsapp.net",
			wantIndent: "    ",
		},
		{
			name:       "zero-space indent mute",
			initial:    "mute:\n- \"alice@s.whatsapp.net\"\n",
			addID:      "bob@s.whatsapp.net",
			wantIndent: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			cfgFile := filepath.Join(tmpDir, "watui.yml")
			if err := os.WriteFile(cfgFile, []byte(tc.initial), 0644); err != nil {
				t.Fatalf("write err: %v", err)
			}

			cfg, err := Load(cfgFile)
			if err != nil {
				t.Fatalf("load err: %v", err)
			}

			if strings.HasPrefix(tc.initial, "pin:") {
				if err := cfg.AddPinChat(tc.addID); err != nil {
					t.Fatalf("AddPinChat err: %v", err)
				}
			} else {
				if err := cfg.AddMuteChat(tc.addID); err != nil {
					t.Fatalf("AddMuteChat err: %v", err)
				}
			}

			data, err := os.ReadFile(cfgFile)
			if err != nil {
				t.Fatalf("read err: %v", err)
			}
			wantLine := tc.wantIndent + "- \"" + tc.addID + "\""
			if !strings.Contains(string(data), "\n"+wantLine+"\n") {
				t.Errorf("expected line %q in:\n%s", wantLine, string(data))
			}

			reloaded, err := Load(cfgFile)
			if err != nil {
				t.Fatalf("updated YAML failed to parse: %v\ncontent:\n%s", err, string(data))
			}
			if strings.HasPrefix(tc.initial, "pin:") {
				if !reloaded.IsPinned(tc.addID) || !reloaded.IsPinned("alice@s.whatsapp.net") {
					t.Errorf("expected both pins present after reload, got %v", reloaded.GetPinned())
				}
			} else {
				if !reloaded.IsMuted(tc.addID) || !reloaded.IsMuted("alice@s.whatsapp.net") {
					t.Errorf("expected both mutes present after reload, got %v", reloaded.GetMuted())
				}
			}
		})
	}
}

func TestConfigFlowSequencesAndDocMarkers(t *testing.T) {
	tmpDir := t.TempDir()

	// 1. Empty flow sequence: pin: []
	emptyFlow := filepath.Join(tmpDir, "empty_flow.yml")
	if err := os.WriteFile(emptyFlow, []byte("pin: []\n"), 0644); err != nil {
		t.Fatalf("write err: %v", err)
	}
	cfg1, err := Load(emptyFlow)
	if err != nil {
		t.Fatalf("load err: %v", err)
	}
	if err := cfg1.AddPinChat("alice@s.whatsapp.net"); err != nil {
		t.Fatalf("AddPinChat err: %v", err)
	}
	emptyFlowData, _ := os.ReadFile(emptyFlow)
	if string(emptyFlowData) != "pin: [\"alice@s.whatsapp.net\"]\n" {
		t.Errorf("expected flow sequence preserved for pin: [], got %q", string(emptyFlowData))
	}
	reloaded1, err := Load(emptyFlow)
	if err != nil {
		t.Fatalf("reload empty_flow err: %v", err)
	}
	if !reloaded1.IsPinned("alice@s.whatsapp.net") {
		t.Errorf("expected alice pinned")
	}

	// 2. Non-empty flow sequence: mute: ["alice@s.whatsapp.net"] # [keep comment]
	flowFile := filepath.Join(tmpDir, "flow.yml")
	if err := os.WriteFile(flowFile, []byte("mute: [\"alice@s.whatsapp.net\"] # [keep comment]\n"), 0644); err != nil {
		t.Fatalf("write err: %v", err)
	}
	cfg2, err := Load(flowFile)
	if err != nil {
		t.Fatalf("load err: %v", err)
	}
	if err := cfg2.AddMuteChat("bob@s.whatsapp.net"); err != nil {
		t.Fatalf("AddMuteChat err: %v", err)
	}
	reloaded2, err := Load(flowFile)
	if err != nil {
		t.Fatalf("reload flow err: %v", err)
	}
	if !reloaded2.IsMuted("alice@s.whatsapp.net") || !reloaded2.IsMuted("bob@s.whatsapp.net") {
		t.Errorf("expected both muted, got %v", reloaded2.GetMuted())
	}
	if err := reloaded2.RemoveMuteChat("alice@s.whatsapp.net"); err != nil {
		t.Fatalf("RemoveMuteChat err: %v", err)
	}
	reloaded2b, err := Load(flowFile)
	if err != nil {
		t.Fatalf("reload flow after remove err: %v", err)
	}
	if reloaded2b.IsMuted("alice@s.whatsapp.net") || !reloaded2b.IsMuted("bob@s.whatsapp.net") {
		t.Errorf("expected only bob muted after remove, got %v", reloaded2b.GetMuted())
	}
	flowData, _ := os.ReadFile(flowFile)
	if !strings.Contains(string(flowData), "# [keep comment]") {
		t.Errorf("expected trailing comment with brackets preserved, got:\n%s", string(flowData))
	}

	// 3. Leading YAML document marker --- (both at line 1 and after leading comments)
	docFile := filepath.Join(tmpDir, "doc.yml")
	if err := os.WriteFile(docFile, []byte("---\ntheme: dark\n"), 0644); err != nil {
		t.Fatalf("write err: %v", err)
	}
	cfg3, err := Load(docFile)
	if err != nil {
		t.Fatalf("load err: %v", err)
	}
	if err := cfg3.AddPinChat("alice@s.whatsapp.net"); err != nil {
		t.Fatalf("AddPinChat err: %v", err)
	}
	reloaded3, err := Load(docFile)
	if err != nil {
		t.Fatalf("reload doc err: %v", err)
	}
	if !reloaded3.IsPinned("alice@s.whatsapp.net") || reloaded3.Theme != "dark" {
		t.Errorf("expected alice pinned and theme dark, got pins=%v theme=%q", reloaded3.GetPinned(), reloaded3.Theme)
	}

	commentDocFile := filepath.Join(tmpDir, "comment_doc.yml")
	if err := os.WriteFile(commentDocFile, []byte("# header comment\n---\ntheme: dark\n"), 0644); err != nil {
		t.Fatalf("write err: %v", err)
	}
	cfg3b, err := Load(commentDocFile)
	if err != nil {
		t.Fatalf("load err: %v", err)
	}
	if err := cfg3b.AddPinChat("alice@s.whatsapp.net"); err != nil {
		t.Fatalf("AddPinChat err: %v", err)
	}
	reloaded3b, err := Load(commentDocFile)
	if err != nil {
		t.Fatalf("reload comment_doc err: %v", err)
	}
	if !reloaded3b.IsPinned("alice@s.whatsapp.net") || reloaded3b.Theme != "dark" {
		t.Errorf("expected alice pinned and theme dark after comment+doc marker, got pins=%v theme=%q", reloaded3b.GetPinned(), reloaded3b.Theme)
	}

	// 4. Inline comment on list item (no duplicate added, properly removed)
	inlineCommentFile := filepath.Join(tmpDir, "inline_comment.yml")
	if err := os.WriteFile(inlineCommentFile, []byte("pin:\n  - \"alice@s.whatsapp.net\" # best friend\n"), 0644); err != nil {
		t.Fatalf("write err: %v", err)
	}
	cfg4, err := Load(inlineCommentFile)
	if err != nil {
		t.Fatalf("load err: %v", err)
	}
	if err := cfg4.AddPinChat("alice@s.whatsapp.net"); err != nil {
		t.Fatalf("AddPinChat duplicate err: %v", err)
	}
	data4, _ := os.ReadFile(inlineCommentFile)
	if strings.Count(string(data4), "alice@s.whatsapp.net") != 1 {
		t.Errorf("expected no duplicate entry, got:\n%s", string(data4))
	}
	if err := cfg4.RemovePinChat("alice@s.whatsapp.net"); err != nil {
		t.Fatalf("RemovePinChat err: %v", err)
	}
	reloaded4, err := Load(inlineCommentFile)
	if err != nil {
		t.Fatalf("reload inline_comment err: %v", err)
	}
	if reloaded4.IsPinned("alice@s.whatsapp.net") {
		t.Errorf("expected alice unpinned")
	}

	// 5. muted: alias in AddMuteChat
	mutedAliasFile := filepath.Join(tmpDir, "muted_alias.yml")
	if err := os.WriteFile(mutedAliasFile, []byte("muted:\n  - \"alice@s.whatsapp.net\"\n"), 0644); err != nil {
		t.Fatalf("write err: %v", err)
	}
	cfg5, err := Load(mutedAliasFile)
	if err != nil {
		t.Fatalf("load err: %v", err)
	}
	if err := cfg5.AddMuteChat("bob@s.whatsapp.net"); err != nil {
		t.Fatalf("AddMuteChat err: %v", err)
	}
	data5, _ := os.ReadFile(mutedAliasFile)
	if strings.Contains(string(data5), "\nmute:") || strings.HasPrefix(string(data5), "mute:") {
		t.Errorf("expected bob added to existing muted: section instead of creating mute:, got:\n%s", string(data5))
	}
}

func TestConfigLineEndingsPreserved(t *testing.T) {
	tmpDir := t.TempDir()

	// 1. CRLF file stays pure CRLF across add/remove pin & mute
	crlfFile := filepath.Join(tmpDir, "crlf.yml")
	crlfContent := "# config\r\ntheme: dark\r\n# pin:\r\n#   - \"old\"\r\n"
	if err := os.WriteFile(crlfFile, []byte(crlfContent), 0644); err != nil {
		t.Fatalf("write err: %v", err)
	}
	cfg, err := Load(crlfFile)
	if err != nil {
		t.Fatalf("load err: %v", err)
	}

	if err := cfg.AddPinChat("alice@s.whatsapp.net"); err != nil {
		t.Fatalf("AddPinChat err: %v", err)
	}
	data, _ := os.ReadFile(crlfFile)
	assertPureLineEnding(t, data, true)

	if err := cfg.AddMuteChat("bob@s.whatsapp.net"); err != nil {
		t.Fatalf("AddMuteChat err: %v", err)
	}
	data, _ = os.ReadFile(crlfFile)
	assertPureLineEnding(t, data, true)

	if err := cfg.RemovePinChat("alice@s.whatsapp.net"); err != nil {
		t.Fatalf("RemovePinChat err: %v", err)
	}
	data, _ = os.ReadFile(crlfFile)
	assertPureLineEnding(t, data, true)

	if err := cfg.RemoveMuteChat("bob@s.whatsapp.net"); err != nil {
		t.Fatalf("RemoveMuteChat err: %v", err)
	}
	data, _ = os.ReadFile(crlfFile)
	assertPureLineEnding(t, data, true)

	if _, err := Load(crlfFile); err != nil {
		t.Fatalf("reload CRLF file failed: %v", err)
	}

	// 2. Mixed CRLF/LF file gets normalized to pure CRLF
	mixedFile := filepath.Join(tmpDir, "mixed.yml")
	mixedContent := "pin:\r\n  - \"bob@s.whatsapp.net\"\n  - \"alice@s.whatsapp.net\"\r\n"
	if err := os.WriteFile(mixedFile, []byte(mixedContent), 0644); err != nil {
		t.Fatalf("write err: %v", err)
	}
	cfgMixed, err := Load(mixedFile)
	if err != nil {
		t.Fatalf("load err: %v", err)
	}
	if err := cfgMixed.AddPinChat("charlie@s.whatsapp.net"); err != nil {
		t.Fatalf("AddPinChat err: %v", err)
	}
	data, _ = os.ReadFile(mixedFile)
	assertPureLineEnding(t, data, true)

	// 3. LF file stays pure LF
	lfFile := filepath.Join(tmpDir, "lf.yml")
	lfContent := "# config\ntheme: dark\n"
	if err := os.WriteFile(lfFile, []byte(lfContent), 0644); err != nil {
		t.Fatalf("write err: %v", err)
	}
	cfgLF, err := Load(lfFile)
	if err != nil {
		t.Fatalf("load err: %v", err)
	}
	if err := cfgLF.AddPinChat("alice@s.whatsapp.net"); err != nil {
		t.Fatalf("AddPinChat err: %v", err)
	}
	data, _ = os.ReadFile(lfFile)
	assertPureLineEnding(t, data, false)

	// 4. Newly created file uses OS default line ending
	newFile := filepath.Join(tmpDir, "new.yml")
	cfgNew := &Config{SourcePath: newFile}
	if err := cfgNew.AddPinChat("alice@s.whatsapp.net"); err != nil {
		t.Fatalf("AddPinChat new file err: %v", err)
	}
	data, _ = os.ReadFile(newFile)
	assertPureLineEnding(t, data, runtime.GOOS == "windows")
}

func TestExampleConfigCRLFAddRemove(t *testing.T) {
	exampleBytes, err := os.ReadFile(filepath.Join("..", "..", "watui.example.yaml"))
	if err != nil {
		t.Fatalf("read example err: %v", err)
	}
	// Normalize example to CRLF to simulate Windows watui.yml
	crlfExample := strings.ReplaceAll(strings.ReplaceAll(string(exampleBytes), "\r\n", "\n"), "\n", "\r\n")

	tmpDir := t.TempDir()
	cfgFile := filepath.Join(tmpDir, "watui.yml")
	if err := os.WriteFile(cfgFile, []byte(crlfExample), 0644); err != nil {
		t.Fatalf("write err: %v", err)
	}

	cfg, err := Load(cfgFile)
	if err != nil {
		t.Fatalf("load err: %v", err)
	}
	if err := cfg.AddPinChat("120363311130744191@g.us"); err != nil {
		t.Fatalf("AddPinChat err: %v", err)
	}
	if err := cfg.AddMuteChat("919876543210@s.whatsapp.net"); err != nil {
		t.Fatalf("AddMuteChat err: %v", err)
	}

	data, _ := os.ReadFile(cfgFile)
	assertPureLineEnding(t, data, true)

	reloaded, err := Load(cfgFile)
	if err != nil {
		t.Fatalf("reload err: %v", err)
	}
	if !reloaded.IsPinned("120363311130744191@g.us") {
		t.Errorf("expected pinned chat after reload")
	}
	if !reloaded.IsMuted("919876543210@s.whatsapp.net") {
		t.Errorf("expected muted chat after reload")
	}
}

func TestNotifyWhenUnfocusedConfig(t *testing.T) {
	emptyCfg := &Config{}
	if emptyCfg.GetNotificationConfig().NotifyWhenUnfocused {
		t.Errorf("expected notify_when_unfocused false by default")
	}

	tmpDir := t.TempDir()
	cfgFile := filepath.Join(tmpDir, "watui.yaml")
	yamlContent := `
notifications:
  enabled: true
  sound: true
  notify_when_unfocused: true
`
	if err := os.WriteFile(cfgFile, []byte(yamlContent), 0644); err != nil {
		t.Fatalf("write err: %v", err)
	}
	cfg, err := Load(cfgFile)
	if err != nil {
		t.Fatalf("load err: %v", err)
	}
	if !cfg.GetNotificationConfig().NotifyWhenUnfocused {
		t.Errorf("expected notify_when_unfocused true when set under notifications")
	}

	// Singular alias: notification.notify_when_unfocused
	aliasFile := filepath.Join(tmpDir, "alias.yaml")
	aliasYAML := "notification:\n  notify_when_unfocused: true\n"
	if err := os.WriteFile(aliasFile, []byte(aliasYAML), 0644); err != nil {
		t.Fatalf("write alias err: %v", err)
	}
	aliasCfg, err := Load(aliasFile)
	if err != nil {
		t.Fatalf("load alias err: %v", err)
	}
	if !aliasCfg.GetNotificationConfig().NotifyWhenUnfocused {
		t.Errorf("expected notify_when_unfocused true when set under notification alias")
	}

	// Clone() isolates mutable slices/maps
	base := &Config{
		Mute:    []string{"a@s.whatsapp.net"},
		Preview: PreviewConfig{Extensions: map[string]string{"pdf": "zathura"}},
	}
	cloned := base.Clone()
	base.Mute[0] = "mutated"
	base.Preview.Extensions["pdf"] = "evince"
	if cloned.Mute[0] != "a@s.whatsapp.net" || cloned.Preview.Extensions["pdf"] != "zathura" {
		t.Errorf("Clone() shared mutable state: mute=%v ext=%v", cloned.Mute, cloned.Preview.Extensions)
	}
}

func TestShowHintsConfig(t *testing.T) {
	// 1. Default (nil / empty Config) -> hints enabled
	var nilCfg *Config
	if !nilCfg.IsHintsEnabled() {
		t.Errorf("expected nil Config.IsHintsEnabled() true by default")
	}
	var emptyCfg Config
	if !emptyCfg.IsHintsEnabled() {
		t.Errorf("expected empty Config.IsHintsEnabled() true by default")
	}

	tmpDir := t.TempDir()

	// 2. show_hints: false disables hints
	falseFile := filepath.Join(tmpDir, "hints_false.yaml")
	if err := os.WriteFile(falseFile, []byte("show_hints: false\n"), 0644); err != nil {
		t.Fatalf("write err: %v", err)
	}
	cfgFalse, err := Load(falseFile)
	if err != nil {
		t.Fatalf("Load err: %v", err)
	}
	if cfgFalse.IsHintsEnabled() {
		t.Errorf("expected IsHintsEnabled() false for show_hints: false")
	}

	// 3. Kebab-case show-hints: false
	kebabFile := filepath.Join(tmpDir, "hints_kebab.yaml")
	if err := os.WriteFile(kebabFile, []byte("show-hints: false\n"), 0644); err != nil {
		t.Fatalf("write err: %v", err)
	}
	cfgKebab, err := Load(kebabFile)
	if err != nil {
		t.Fatalf("Load kebab err: %v", err)
	}
	if cfgKebab.IsHintsEnabled() {
		t.Errorf("expected IsHintsEnabled() false for show-hints: false")
	}

	// 4. Aliases hints: false and disable_hints: true
	aliasFile := filepath.Join(tmpDir, "hints_alias.yaml")
	if err := os.WriteFile(aliasFile, []byte("hints: false\n"), 0644); err != nil {
		t.Fatalf("write alias err: %v", err)
	}
	cfgAlias, err := Load(aliasFile)
	if err != nil {
		t.Fatalf("Load alias err: %v", err)
	}
	if cfgAlias.IsHintsEnabled() {
		t.Errorf("expected IsHintsEnabled() false for hints: false")
	}

	disableFile := filepath.Join(tmpDir, "hints_disable.yaml")
	if err := os.WriteFile(disableFile, []byte("disable_hints: true\n"), 0644); err != nil {
		t.Fatalf("write disable err: %v", err)
	}
	cfgDisable, err := Load(disableFile)
	if err != nil {
		t.Fatalf("Load disable err: %v", err)
	}
	if cfgDisable.IsHintsEnabled() {
		t.Errorf("expected IsHintsEnabled() false for disable_hints: true")
	}

	// 5. show_hints: true keeps hints enabled
	trueFile := filepath.Join(tmpDir, "hints_true.yaml")
	if err := os.WriteFile(trueFile, []byte("show_hints: true\n"), 0644); err != nil {
		t.Fatalf("write true err: %v", err)
	}
	cfgTrue, err := Load(trueFile)
	if err != nil {
		t.Fatalf("Load true err: %v", err)
	}
	if !cfgTrue.IsHintsEnabled() {
		t.Errorf("expected IsHintsEnabled() true for show_hints: true")
	}
}
