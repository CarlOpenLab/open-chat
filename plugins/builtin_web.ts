import { registerFrontendPlugin } from "../web/src/plugin/registry";
import { workspaceNotesPlugin } from "./workspace-notes/frontend";

/**
 * Registers all built-in source plugins with the Vue PluginRegistry.
 * Add new built-in plugins here without touching upstream web/src files.
 */
export function registerBuiltinPlugins(): void {
  registerFrontendPlugin(workspaceNotesPlugin);
}
