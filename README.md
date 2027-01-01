# watui

[![CI](https://github.com/Arun0A/watui/actions/workflows/ci.yaml/badge.svg)](https://github.com/Arun0A/watui/actions/workflows/ci.yaml)
[![Go Version](https://img.shields.io/badge/Go-1.26+-00ADD8?style=flat&logo=go)](https://go.dev)
[![Platform](https://img.shields.io/badge/Platform-Linux%20%7C%20macOS%20%7C%20Windows-blue)](https://github.com/Arun0A/watui/releases)

A minimal WhatsApp TUI, specifically designed to reduce dependency on a browser or desktop application.

<p align="center">
  <img src="./demo.gif" alt="iblind demo">
</p>

**Philosophy**: Most of the time you do not require past conversation context visible for a reply. And you often have to keep whatsapp (either in web or desktop-app) open anticipating a message from someone, this eats up a lot of RAM of your system (which you were saving for absolutely nothing).

So WA-TUI, just shows you the unread messages with message context persisting only for your active session. Although, you can start a new chat with any contact on demand. It is however a stripped down version of WhatsApp.

### What you can do:
- Media and document preview (and saving them ofc)
- View statuses of your contacts
- Read-receipts supported
- Load chat history on-demand
- Attach files without leaving the terminal emulator
- Initiate a message to a WA number
- Ghost your nemesis by adding them in your config
- Desktop notification

idk, probably there are stuff that you can't do... but i dont really see the need for them, point them out if you disagree.
However, if you really feel that you would not want to compromise on these, you should be using the official web or desktop version for such tasks.

I must repeat, WATUI is not a replacement to the official WhatsApp, it's just what you need most of the time.

If you are concerned about security, the db is only accessible in your machine, encrypted with a key and your machine-id (guid). I would rather trust my local machine than a google's server.

## Themes

|    |    |    |
|:-------:|:-------:|:---------:|
|<img src="/themes/default.gif" width="247">|<img src="/themes/nocturne.gif" width="247">|<img src="/themes/swiss.gif" width="247">|
|[**Default**](https://github.com/Arun0A/watui/blob/master/themes/default-theme.yaml)|[**Nocturne**](https://github.com/Arun0A/watui/blob/master/themes/nocturne-theme.yaml)|[**Swiss**](https://github.com/Arun0A/watui/blob/master/themes/swiss-theme.yaml)|
|    |    |    |
|<img src="/themes/outrun.gif" width="247">|<img src="/themes/ukiyoe.gif" width="247">|<img src="/themes/amber.gif" width="247">|
|[**Outrun**](https://github.com/Arun0A/watui/blob/master/themes/outrun-theme.yaml)|[**Ukiyo-e**](https://github.com/Arun0A/watui/blob/master/themes/ukiyoe-theme.yaml)|[**Amber**](https://github.com/Arun0A/watui/blob/master/themes/amber-theme.yaml)|

Copy the yaml file and point the theme file in your config to apply.

## Installation

Pre-built binaries are available on the [**Releases Page**](https://github.com/Arun0A/watui/releases).

### Linux

1. Download `watui-linux-amd64.tar.gz` (x86_64) or `watui-linux-arm64.tar.gz` (ARM64) from the latest release:
   ```bash
   tar -xzf watui-linux-amd64.tar.gz # or watui-linux-arm64.tar.gz
   cd watui-linux-*
   ```
2. Move the binary into your `PATH`:
   ```bash
   install -m 755 watui ~/.local/bin/watui
   # (Ensure ~/.local/bin is in your $PATH)
   ```
3. *(Optional)* Set up your config:
   ```bash
   mkdir -p ~/.config/watui
   cp watui.example.yaml ~/.config/watui/config.yaml
   ```

#### Using Nix Flakes (NixOS / any distro with Nix)
```bash
# Run directly without installing:
nix run github:Arun0A/watui

# Or start a development shell:
nix develop github:Arun0A/watui
```

---

### Windows

1. Download `watui-windows-amd64-portable.zip` (x86_64) or `watui-windows-arm64-portable.zip` (ARM64) from the latest release.
2. Extract the zip file anywhere (e.g. `C:\Tools\watui` or your preferred location).
3. The folder contains `watui.exe` and `watui.yaml`.
4. Launch `watui.exe` from PowerShell, Command Prompt, or Windows Terminal:
   ```powershell
   .\watui.exe
   ```
   *(Optional)* To run `watui` from any terminal, add the folder containing `watui.exe` to your Windows `Path` environment variable.

---

### macOS

[I don't own a macOS machine, reporting any reviews/issues is appreciated]

1. Download `watui-darwin-arm64.tar.gz` (Apple Silicon) or `watui-darwin-amd64.tar.gz` (Intel) from the Releases page:
   ```bash
   tar -xzf watui-darwin-arm64.tar.gz # or watui-darwin-amd64.tar.gz
   cd watui-darwin-*
   ```
2. Move the binary into your `PATH`:
   ```bash
   sudo install -m 755 watui /usr/local/bin/watui
   # Or to user local bin:
   mkdir -p ~/.local/bin && cp watui ~/.local/bin/
   ```
3. *(Optional)* Setup your configuration:
   ```bash
   mkdir -p ~/.config/watui
   cp watui.example.yaml ~/.config/watui/config.yaml
   ```
4. If macOS Gatekeeper flags the binary on first launch, allow it via:
   ```bash
   xattr -d com.apple.quarantine ~/.local/bin/watui
   ```

---

## First-Time Setup & Pairing

1. Open your terminal and launch:
   ```bash
   watui
   ```
2. A QR code will appear in your terminal.
3. Open **WhatsApp** on your mobile phone:
   - Tap **Settings** (or ⋮ on Android) ➔ **Linked Devices** ➔ **Link a Device**.
4. Scan the QR code in your terminal.
5. You're in! Your session credentials are saved in your local encrypted database. Future launches connect immediately.

Note: Give it some time to sync, it might seem a bit laggy in the first startup (might even crash), do not panic, just give it some time. Also, it is suggested to start the daemon after pairing for the first time to sync the state in the background (so that you dont have to keep it open while it does), post that, it is up to you whether you wish to use the daemon or not.

---

## Keybindings

[Most of them are provided as hint as you use watui.]

### Inbox View (Main Screen)
| Key | Action |
| :--- | :--- |
| <kbd>j</kbd> / <kbd>k</kbd> (or <kbd>Ctrl</kbd>+<kbd>n</kbd> / <kbd>Ctrl</kbd>+<kbd>p</kbd>) | Navigate unread / pinned conversations |
| <kbd>g</kbd> / <kbd>Home</kbd> | Jump to top of conversation list |
| <kbd>G</kbd> / <kbd>End</kbd> | Jump to bottom of conversation list |
| <kbd>Enter</kbd> / <kbd>l</kbd> | Open selected conversation |
| <kbd>a</kbd> | Toggle Archived chats section (press again or <kbd>Esc</kbd> to return) |
| <kbd>Shift</kbd>+<kbd>a</kbd> / <kbd>A</kbd> | Archive / Unarchive selected conversation |
| <kbd>Shift</kbd>+<kbd>m</kbd> / <kbd>M</kbd> | Toggle global mute (1h, 8h, always) |
| <kbd>m</kbd> | Toggle local mute in `watui.yaml` |
| <kbd>p</kbd> | Toggle local pin in `watui.yaml` |
| <kbd>n</kbd> | Start a new chat (search all contacts & groups) |
| <kbd>Ctrl</kbd>+<kbd>h</kbd> / <kbd>Ctrl</kbd>+<kbd>/</kbd> | Open all keybinds menu (also <kbd>F1</kbd>) |
| <kbd>q</kbd> / <kbd>Ctrl</kbd>+<kbd>c</kbd> | Quit watui |

### Chat View
| Key | Action |
| :--- | :--- |
| `Type text` + <kbd>Enter</kbd> | Send message (quotes selected message if replying) |
| <kbd>Esc</kbd> | Cancel reply / Back to inbox |
| <kbd>Ctrl</kbd> + <kbd>h</kbd> / <kbd>Ctrl</kbd> + <kbd>/</kbd> | Open all keybinds menu (also <kbd>F1</kbd>) |
| <kbd>Alt</kbd> + <kbd>j</kbd> / <kbd>k</kbd> | Navigate through every message in the chat (message hover mode) |
| <kbd>J</kbd> / <kbd>K</kbd> *(while hovering)* | Jump to next / previous media message |
| <kbd>Alt</kbd> + <kbd>m</kbd> | Jump to media messages from message box |
| <kbd>r</kbd> *(while hovering)* | Reply to selected message (focuses message box) |
| <kbd>Alt</kbd> + <kbd>r</kbd> *(while hovering)* | Reply privately to a group message sender in DM (focuses message box) |
| <kbd>Shift</kbd> + <kbd>r</kbd> *(while hovering)* | React to selected message with emoji (or remove reaction) |
| <kbd>e</kbd> *(while hovering)* | Edit hovered sent message in message box |
| <kbd>i</kbd> *(while hovering)* | View message info (read receipts & delivery details for sent messages) |
| <kbd>y</kbd> *(while hovering / multi-select)* | Copy hovered or selected messages (text only) to clipboard |
| <kbd>l</kbd> *(while hovering)* | Open link(s) in default browser |
| <kbd>p</kbd> *(while hovering)* | Preview selected media or open document prompt |
| <kbd>Space</kbd> *(while hovering)* | For multiple selection of messages |
| <kbd>s</kbd> *(while hovering / multi-select)* | Save hovered media or selected messages to default download dir |
| <kbd>Shift</kbd> + <kbd>s</kbd> / <kbd>S</kbd> *(while hovering / multi-select)* | Choose download location via file picker (`yazi`, etc.) and save |
| <kbd>d</kbd> *(while hovering / multi-select)* | Delete hovered or selected messages for you (confirms y/N) |
| <kbd>Shift</kbd> + <kbd>d</kbd> *(while hovering / multi-select)* | Delete hovered or selected messages for everyone, if possible (confirms y/N) |
| <kbd>Esc</kbd> *(while hovering)* | Clear selection (or return to message box) |
| <kbd>Alt</kbd> + <kbd>p</kbd> | Preview most recent media attachment (or preview highlighted chat in inbox) |
| <kbd>Alt</kbd> + <kbd>x</kbd> | Stop media / audio playback immediately |
| <kbd>Ctrl</kbd> + <kbd>v</kbd> / <kbd>Alt</kbd> + <kbd>v</kbd> | Paste image, file, or text from clipboard into message box (`file:///...`) |
| <kbd>Alt</kbd> + <kbd>f</kbd> | Open file picker to attach and send a file |
| <kbd>Ctrl</kbd> + <kbd>u</kbd> | Fetch 5 older messages on demand (when `persist_chat_history` is enabled) / Scroll up |
| <kbd>PgUp</kbd> / <kbd>PgDn</kbd> (or <kbd>Ctrl</kbd>+<kbd>y</kbd> / <kbd>e</kbd>) | Scroll conversation history up / down |
| <kbd>Alt</kbd> + <kbd>Enter</kbd> / <kbd>Ctrl</kbd>+<kbd>j</kbd> | Insert newline (multi-line message) |
| `!emoji` / `!react` | Open emoji picker window (search by CLDR name <kbd>Enter</kbd> to insert in draft, <kbd>Esc</kbd> to cancel) |

---

## Background Notification Daemon


```bash
watui -d                  # Start daemon in background (or: watui daemon start)
watui daemon status       # Check daemon status (or: watui -d status)
watui daemon stop         # Stop the background daemon (or: watui -d stop)
watui daemon restart      # Restart daemon (or: watui -d restart)
```

- When the daemon is running, launching `watui` attaches via local IPC for an instantaneous startup.
- If the daemon is not running, `watui` automatically runs standalone as normal.
- Consumes ~15-20 MB of RAM (50x less than WhatsApp Web or Desktop).
- Notification are configurable in the config file.

---

## Headless CLI Message Sending (`--no-tui`)

Send WhatsApp messages directly from the terminal, shell scripts, or CI/CD pipelines without opening the TUI:

```bash
# 1. Send plain text message to contact/group/phone JID
watui --no-tui 123456789@s.whatsapp.net "Hello from terminal script!"

# 2. Pipe message from stdin
echo "Disk usage warning: 92%" | watui --no-tui 123456789@s.whatsapp.net -

# 3. Send file attachment or media with optional caption
watui --no-tui 123456789@s.whatsapp.net "file:///path/to/report.pdf Weekly status report"

# 4. JSON output format (for scripts & API integrations)
watui --no-tui -json 123456789@s.whatsapp.net "Status check"
```

### Contact Picker (New Chat)
| Key | Action |
| :--- | :--- |
| `Type query` | Real-time fuzzy filter contacts and groups |
| <kbd>Ctrl</kbd> + <kbd>n</kbd> / <kbd>p</kbd> | Select contact / group |
| <kbd>Enter</kbd> | Open chat window |
| <kbd>Esc</kbd> | Cancel and return to inbox |

---

## Configuration (`watui.yaml`)

`watui` automatically checks for a config file at:
1. `./watui.yaml` *(Current working directory)*
2. `~/.config/watui/config.yaml` *(Linux / macOS)*
3. `%APPDATA%\watui\config.yaml` *(Windows)*
4. Or pass explicitly: `watui -config /path/to/custom.yaml`
(5. Media cache directory is the standard cache location of your OS.)

See [**`watui.example.yaml`**](watui.example.yaml) for a full documented template:

```yaml
# 1. Pinned chats
pin:
  - "91XXXXXX9-15XXXXXX2@g.us" # JID or name supported

# 2. Hidden chats (completely excluded from unread inbox & contacts)
hide:
  - "*@newsletter"         # Hide all WhatsApp Channels
  - "status@broadcast"     # Hide WhatsApp Status updates

# 3. Muted chats (silences notifications only; still shows in unread inbox)
mute:
  - "High Volume Group"

# 4. Media Preview Commands (defaults to OS / MIME default: xdg-open on Linux, open on macOS, default app on Windows)
preview:
  image: "feh -."        # Optional override (e.g. feh, mpv --loop=inf)
  video: "mpv"           # Optional override
  document: "xdg-open"   # General document fallback
  extensions:            
    pdf: "sioyek"
    txt: "nvim"
    log: "less"

# 5. File Picker Command (Alt+F)
# Supported: yazi, ranger, lf, nnn, fzf, zenity, kdialog
file_picker: "yazi"

# 6. Custom Companion Device Name
device_name: "WA-TUI"

# 7. Database Directory or Path (Optional)
# db_dir: "~/.local/share/watui"      # Stores watui.db inside this folder
# db_path: "~/.local/share/watui/watui.db"

# 8. Include / Alternate Config File (Optional)
# config_file: "~/.config/watui/config.yaml"

# 9. Notifications (Banners & Sound Effects)
# Disabled by default. Muted chats never trigger alerts.
notifications:
  enabled: true          # Master toggle: set to true to enable alerts
  banner: true            # Desktop notification banner (notify-send on Linux, toast on Windows, macOS)
  sound: true             # Audio chime on incoming message
  # sound_path: ""          # Custom audio file path (defaults to assets/default.mp3)
  # only_on_mention: true   # Group chats: notify only when mentioned/tagged (@you). Works irrespective of archive status (default: false)

# 10. Chat Reactions Display (Optional)
# Set to true to completely hide reactions in chat view (false by default)
# disable_reactions: false

# 11. Clipboard Paste Support (Optional)
# Set to false to disable pasting images/files/text from clipboard (true by default)
# clipboard_paste: true

# 12. Media Cache Expiration & Cleanup (Optional)
# expire_media: 72       # Cache lifetime in hours (default: 72 hours / 3 days; 0 to disable expiration)
# clear_on_exit: false   # Set to true to clear all cached media on TUI exit (default: false)

# 13. Emoji & Reaction Display Mode (Optional)
# Controls how emojis/reactions are displayed in the terminal:
#   "icon" (default) - Native Unicode emoji glyphs
#   "text"           - Unicode CLDR short name (e.g. :thumbs up:, :grinning face:), ideal for Linux TTY/consoles
# display_emoji: icon

# 14. Keyboard Shortcut Hints (Optional)
# Set to false to hide all keybind hints across the UI (true by default)
# show_hints: true
```

### Theme Customization (`theme.yaml`)

By default, `watui` uses a built-in Catppuccin Mocha color palette without requiring any extra files.

To customize colors, create a `theme.yaml` in your configuration directory (`~/.config/watui/theme.yaml`) or next to the `watui` executable. You can override any key, or just a few. Omitted keys automatically fall back to their default values.

See [**`theme.example.yaml`**](theme.example.yaml) for all available color options and documentation.

---

## Building from Source

### Prerequisites
- **Go 1.26+** (or Go 1.24+)
- **GCC / Clang** (CGO is required by the SQLCipher SQLite engine)

```bash
# 1. Clone repository
git clone https://github.com/Arun0A/watui.git
cd watui

# 2. Build executable
go build -o watui ./cmd/watui

# 3. Run
./watui
```

---

## Questions?

If you have any questions, go to the discussion panel.

If find any major issues, create an issue.

If you want to contribute, create an issue, and then create a PR (resolving the issue).

If you want to thank me... your welcome :) (consider giving me a star?)

---

## License

This project is licensed under the [MIT License](LICENSE).
