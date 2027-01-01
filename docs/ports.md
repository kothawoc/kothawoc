# Windows and macOS

Not started. This is what was found on 2027-01-01, by compiling for both and reading the code. The compiler stops at the first errors, so more will turn up.

- Of about 65,000 lines, 3,400 are in files that are tied to Linux. Sync, mail, calendars, groups, chat and the window should carry over.
- The first errors are only in `clipboard/wayland.go` and `remote/ei.go` (Windows), and that the Tor library has to be built. go-arti supports both systems.
- On Linux, a library and programs for Windows can be built with MinGW. For macOS this needs Apple's SDK, so a Mac or GitHub's.

## Steps

1. **Basic:** the window, tray, pairing, sync, mail, calendars, contacts, groups, chat, sending files, and the clipboard, through Qt. An installer.
2. **The rest:** remote control, screen sharing with sound, media keys, notifications. These need each system's own interfaces:

| | Windows | macOS |
|---|---|---|
| Controlling, and being controlled | `SendInput`, low-level hooks | `CGEvent`, with permission for Accessibility and Input Monitoring |
| Screen | Qt's `QScreenCapture` | the same, with permission for Screen Recording |
| Sound of the computer | WASAPI loopback | ScreenCaptureKit |
| Players | System Media Transport Controls | no public interface for those of other programs |
| Passwords | Credential Manager (go-keyring has it) | Keychain (go-keyring has it) |

Claude's rough guess of its own time, most of it waiting for builds: for Windows 1 to 3 hours for the first step and 3 to 6 for the second, for
macOS 2 to 4 and 4 to 8. Testing by people comes on top, and is more.

## Testing

- Wine: the command, Tor, sync, and probably the window. Not remote control, screen, sound or the installer's finer points.
- GitHub has Windows and macOS computers that are free for public projects, for building, tests and pictures of the window.
- A trial version of Windows in a virtual machine needs about 40 GB.
- macOS needs a real Mac. Go 1.26 and Qt 6.8 want macOS 12 or later, Go 1.27 wants 13 (from memory, to be checked).

## Giving it out

Unsigned programs bring up warnings. Apple's membership for signing costs about $99 a year. Without it, people have to allow the program in the system settings.

Windows first, then macOS, once the versions for Linux and Android have had more real use.

Package managers, as of January 2027:

- Homebrew's official casks have to pass Apple's check, so they need the signature, and a project has to be well known. A tap of our own can have a cask
  without it, but macOS still blocks the program at first. To be tried: a formula in our own tap, which builds the program on the user's Mac, or brings
  it ready-made. Those should not be blocked.
- On Windows, a Scoop bucket of our own or winget.
