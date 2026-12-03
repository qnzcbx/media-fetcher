type BrandShape =
  | { tag: "path"; attrs: { d: string; "fill-rule"?: "evenodd" | "nonzero"; "clip-rule"?: "evenodd" | "nonzero" } }
  | { tag: "rect"; attrs: { x: number; y: number; width: number; height: number; rx: number } };

export interface BrandDefinition {
  name: string;
  viewBox: string;
  color: string;
  source: string;
  license: string;
  style: "outline" | "solid";
  defaultStrokeWidth?: number;
  shapes: BrandShape[];
}

export const brands = {
  bilibili: {
    name: "Bilibili", viewBox: "0 0 48 48", color: "#00a1d6",
    source: "https://icon-sets.iconify.design/arcticons/bilibili/",
    license: "CC-BY-SA-4.0", style: "outline", defaultStrokeWidth: 2.5,
    shapes: [
      { tag: "rect", attrs: { width: 35.733, height: 26.558, x: 6.134, y: 9.403, rx: 6.753 } },
      { tag: "path", attrs: { d: "m17.483 4.5l2.925 4.903m-7.149 12.282l6.824-2.726M30.517 4.5l-2.925 4.903m7.149 12.282l-6.824-2.726m1.137 5.957c-.582 1.472-1.15 2.54-2.527 2.54c-1.074 0-1.666-.498-2.527-1.836c-.861 1.338-1.453 1.836-2.527 1.836c-1.377 0-1.945-1.068-2.527-2.54m7.022 11.045v2.033s8.691.29 8.691 5.506H13.341c0-5.217 8.691-5.506 8.691-5.506v-2.033" } },
    ],
  },
  lofter: {
    name: "LOFTER", viewBox: "0 0 48 48", color: "#2dbe60",
    source: "https://icon-sets.iconify.design/arcticons/lofter/",
    license: "CC-BY-SA-4.0", style: "outline", defaultStrokeWidth: 3,
    shapes: [
      { tag: "path", attrs: { d: "m21.074 29.336l-.162-20.194c.201-3.091-6.673-7.562-8.24-4.2l.162 22.294c-.104 6.994 4.915 6.81 8.24 7.27h10.824c5.004-.1 7.402 7.39 4.523 8.077l-8.4.162c-3.18-.093-5.614-1.387-6.463-3.877" } },
    ],
  },
  twitter: {
    name: "X", viewBox: "-2.5 -2.5 29 29", color: "var(--text-main)",
    source: "https://simpleicons.org/?q=x", license: "CC0-1.0", style: "solid",
    shapes: [{ tag: "path", attrs: { d: "M14.234 10.162 22.977 0h-2.072l-7.591 8.824L7.251 0H.258l9.168 13.343L.258 24H2.33l8.016-9.318L16.749 24h6.993zm-2.837 3.299-.929-1.329L3.076 1.56h3.182l5.965 8.532.929 1.329 7.754 11.09h-3.182z" } }],
  },
  bluesky: {
    name: "Bluesky", viewBox: "0 0 24 24", color: "var(--brand-bluesky)",
    source: "https://simpleicons.org/?q=bluesky", license: "CC0-1.0", style: "solid",
    shapes: [{ tag: "path", attrs: { d: "M5.202 2.857C7.954 4.922 10.913 9.11 12 11.358c1.087-2.247 4.046-6.436 6.798-8.501C20.783 1.366 24 .213 24 3.883c0 .732-.42 6.156-.667 7.037c-.856 3.061-3.978 3.842-6.755 3.37c4.854.826 6.089 3.562 3.422 6.299c-5.065 5.196-7.28-1.304-7.847-2.97c-.104-.305-.152-.448-.153-.327c0-.121-.05.022-.153.327c-.568 1.666-2.782 8.166-7.847 2.97c-2.667-2.737-1.432-5.473 3.422-6.3c-2.777.473-5.899-.308-6.755-3.369C.42 10.04 0 4.615 0 3.883c0-3.67 3.217-2.517 5.202-1.026" } }],
  },
  youtube: {
    name: "YouTube", viewBox: "0 0 48 48", color: "#ff0000",
    source: "https://icon-sets.iconify.design/arcticons/youtube/",
    license: "CC-BY-SA-4.0", style: "outline", defaultStrokeWidth: 2.5,
    shapes: [
      { tag: "path", attrs: { d: "M43.2 14.5a5.02 5.02 0 0 0-3.53-3.55C36.56 10.1 24 10.1 24 10.1s-12.56 0-15.67.85A5.02 5.02 0 0 0 4.8 14.5C4 17.64 4 24 4 24s0 6.36.8 9.5a5.02 5.02 0 0 0 3.53 3.55c3.11.85 15.67.85 15.67.85s12.56 0 15.67-.85a5.02 5.02 0 0 0 3.53-3.55C44 30.36 44 24 44 24s0-6.36-.8-9.5Z" } },
      { tag: "path", attrs: { d: "M20 29.8V18.2L30.4 24L20 29.8Z" } },
    ],
  },
} satisfies Record<string, BrandDefinition>;

export type BrandName = keyof typeof brands;
