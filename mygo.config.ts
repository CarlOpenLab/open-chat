import { defineConfig } from "mygo-cli";
import pkg from "./package.json" with { type: "json" };

export default defineConfig({
  // `name` decides the Windows executable file name (open-chat.exe). mygo's
  // updater keeps the *running* executable's name across an update
  // (updater.go swapFiles), so renaming this after a release leaves old
  // installs running the old version forever while the update window keeps
  // offering the new one. scripts/check-app-name.mjs guards this baseline.
  name: "open-chat",
  slug: "open-chat",
  identifier: "com.carlopenlab.openchat",
  version: pkg.version,
  copyright: "© 2026 CarlOpenLab",
  license: "MIT",
  icon: "resources/icon.png",

  devUrl: "http://127.0.0.1:5183",
  devCommand: "pnpm dev:web",
  buildCommand: "pnpm build:web",
  // The frontend is embedded by internal/webdist (go:embed) so that the
  // `serve` mode can reach it too; mygo.SetFrontend hands it to the window.
  bindings: "web/src/gen/mygo.ts",
  out: "build",
  linux: { maintainer: "CarlOpenLab <carlzzz0205@gmail.com>" },
  // Signed updates: `mygo build` signs the release archives and manifests
  // with the private half of this key, the MYGO_UPDATER_PRIVATE_KEY secret.
  // A build without it (development, `pnpm build` from a checkout) still
  // works but writes no update files.
  updates: {
    publicKey: "V8eOju+1G/LLvxDeCbOXqZlztBhDeGzogs7f/iXE+Oc=",
    github: "CarlOpenLab/open-chat",
  },
});
