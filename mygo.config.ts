// The configuration of the app, which `mygo dev` and `mygo build` evaluate with
// Bun, of the command running. The development app (`mygo dev`) opens links of a
// scheme of its own, for the installed app to keep mygo-music:// links:
// plugins' install links are MyGo Music's, which TubeMusic answers too.
//
// TubeMusic targets Windows for now: build with
//   go tool mygo build -platform windows/amd64
// There's no `updates` section: the updater stays off until TubeMusic publishes
// signed releases of its own (see internal/app/app.go).
export default ({ command }: { command: string }) => ({
  name: "TubeMusic",
  identifier: "io.github.pasiparuppu.tubemusic",
  slug: "tubemusic",
  version: "0.1.0",
  out: "build",
  urlSchemes: [command === "dev" ? "mygo-music-dev" : "mygo-music"],
  // resources/icon.png is the icon everywhere; macOS 26 and later prefer
  // this layered one, which builds on a Mac with Xcode 26 compile.
  macos: {
    icon: "icon/AppIcon.icon",
  },
});
