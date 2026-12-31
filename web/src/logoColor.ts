// open-chat emblem color presets shared across Settings -> Appearance, VaneLogo,
// SplashLogo (via --vane-logo-mark), and the dynamic browser favicon.

export const OC_PILL_A_PATH =
  "M 75.36 58.27 A 16.00 16.00 0 0 0 52.73 35.64 L 33.64 54.73 A 16.00 16.00 0 0 0 56.27 77.36 Z";

export const OC_PILL_B_PATH =
  "M 94.36 73.27 A 16.00 16.00 0 0 0 71.73 50.64 L 52.64 69.73 A 16.00 16.00 0 0 0 75.27 92.36 Z";

export const OC_DEFAULT_ACCENT = "#4353ff";

export type LogoColorValue = "" | "#60a5fa" | "#34d399" | "#fb7185";

export interface LogoColorPreset {
  id: "default" | "cobalt" | "emerald" | "coral";
  value: LogoColorValue;
  swatch: string;
  label: string;
  enLabel: string;
}

export const LOGO_COLOR_PRESETS: readonly LogoColorPreset[] = [
  { id: "default", value: "", swatch: "#4353ff", label: "默认蓝", enLabel: "Indigo Blue" },
  { id: "cobalt", value: "#60a5fa", swatch: "#60a5fa", label: "钴蓝", enLabel: "Cobalt Ice" },
  { id: "emerald", value: "#34d399", swatch: "#34d399", label: "翡翠", enLabel: "Emerald" },
  { id: "coral", value: "#fb7185", swatch: "#fb7185", label: "珊瑚", enLabel: "Coral" },
] as const;

export const ALLOWED_LOGO_COLORS: readonly LogoColorValue[] = ["", "#60a5fa", "#34d399", "#fb7185"] as const;

export const LOGO_COLOR_STORAGE_KEY = "x-chat.logoColor";

export function normalizeLogoColor(raw?: string | null): LogoColorValue {
  const v = (raw ?? "").trim().toLowerCase();
  if (v === "#60a5fa" || v === "#34d399" || v === "#fb7185") return v;
  return "";
}

export function logoColorPresetOf(raw?: string | null): LogoColorPreset {
  const norm = normalizeLogoColor(raw);
  return LOGO_COLOR_PRESETS.find((p) => p.value === norm) ?? LOGO_COLOR_PRESETS[0];
}

export function logoMarkColorOf(raw?: string | null): string {
  return normalizeLogoColor(raw) || OC_DEFAULT_ACCENT;
}

export function buildFaviconDataUrl(raw?: string | null): string {
  const accent = logoMarkColorOf(raw);
  const svg =
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 128 128" fill="none">` +
    `<defs>` +
    `<clipPath id="oc-fav-a"><path d="${OC_PILL_A_PATH}"/></clipPath>` +
    `<clipPath id="oc-fav-b"><path d="${OC_PILL_B_PATH}"/></clipPath>` +
    `</defs>` +
    `<rect x="6" y="6" width="116" height="116" rx="28" fill="#FFFFFF" stroke="#E4E7EE" stroke-width="2"/>` +
    `<path d="${OC_PILL_A_PATH}" stroke="${accent}" stroke-width="2.8" clip-path="url(#oc-fav-b)" opacity="0.88"/>` +
    `<path d="${OC_PILL_B_PATH}" stroke="${accent}" stroke-width="2.8" clip-path="url(#oc-fav-a)" opacity="0.88"/>` +
    `<path fill="#14161C" fill-rule="evenodd" clip-rule="evenodd" d="${OC_PILL_A_PATH} ${OC_PILL_B_PATH}"/>` +
    `</svg>`;
  return `data:image/svg+xml,${encodeURIComponent(svg)}`;
}

export function applyLogoColorToDocument(raw?: string | null): void {
  if (typeof document === "undefined") return;
  const norm = normalizeLogoColor(raw);
  const style = document.documentElement?.style;
  if (norm) {
    style?.setProperty?.("--vane-logo-mark", norm);
  } else if (typeof style?.removeProperty === "function") {
    style.removeProperty("--vane-logo-mark");
  } else {
    style?.setProperty?.("--vane-logo-mark", "");
  }
  const link = typeof document.querySelector === "function"
    ? document.querySelector<HTMLLinkElement>('link[rel="icon"]')
    : null;
  if (link) {
    link.href = norm ? buildFaviconDataUrl(norm) : "./favicon.svg";
  }
}
