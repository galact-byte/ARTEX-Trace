// Font keys backed by a distinct font file. Kept free of next/font imports so it can run under node:test.
export const AVAILABLE_FONT_KEYS = ["geist", "geistMono", "geistPixelSquare"] as const;

export type AvailableFontKey = (typeof AVAILABLE_FONT_KEYS)[number];

export const DEFAULT_FONT_KEY: AvailableFontKey = "geist";

// Stored preferences may reference fonts that are no longer offered; fall back to the default.
export function normalizeFontKey(value: string | null | undefined): AvailableFontKey {
  if (!value) return DEFAULT_FONT_KEY;
  return (AVAILABLE_FONT_KEYS as readonly string[]).includes(value) ? (value as AvailableFontKey) : DEFAULT_FONT_KEY;
}
