import type { Entry } from "../mygo";
import { formatFileSize } from "./fileMetadata";

const DOCUMENT_CONTAINER_EXTS = new Set([
  ".epub",
  ".docx",
  ".xlsx",
  ".pptx",
  ".odt",
  ".ods",
  ".odp",
]);

const ARCHIVE_SUFFIXES = [
  ".tar.gz",
  ".tar.bz2",
  ".tar.xz",
  ".tar.zst",
  ".tgz",
  ".tbz2",
  ".txz",
  ".tzst",
  ".zip",
  ".rar",
  ".7z",
  ".tar",
  ".gz",
];

const RE_SPLIT_7Z = /\.7z\.\d{3,}$/i;
const RE_SPLIT_ZIP = /\.zip\.\d{3,}$/i;
const RE_SPLIT_Z = /\.z\d{2,}$/i;
const RE_RAR_PART = /\.part\d+\.rar$/i;
const RE_RAR_OLD = /\.r\d{2,}$/i;

export function isKnownArchiveFilename(nameOrPath?: string): boolean {
  const raw = (nameOrPath || "").trim();
  if (!raw) return false;
  const base = raw.split(/[/\\]/).pop() || raw;
  const lower = base.toLowerCase();
  const dotIdx = lower.lastIndexOf(".");
  if (dotIdx >= 0 && DOCUMENT_CONTAINER_EXTS.has(lower.slice(dotIdx))) {
    return false;
  }
  if (
    RE_SPLIT_7Z.test(base) ||
    RE_SPLIT_ZIP.test(base) ||
    RE_SPLIT_Z.test(base) ||
    RE_RAR_PART.test(base) ||
    RE_RAR_OLD.test(base)
  ) {
    return true;
  }
  return ARCHIVE_SUFFIXES.some((suf) => lower.endsWith(suf));
}

export function isArchiveCard(card: {
  kind?: string;
  finalPath?: string;
  title?: string;
  format?: string;
}): boolean {
  if (card.kind && card.kind !== "file") return false;
  if (card.finalPath && isKnownArchiveFilename(card.finalPath)) return true;
  if (card.title && isKnownArchiveFilename(card.title)) return true;
  if (card.format) {
    const ext = "." + card.format.toLowerCase().replace(/^\./, "");
    if (DOCUMENT_CONTAINER_EXTS.has(ext)) return false;
    if (ARCHIVE_SUFFIXES.includes(ext)) return true;
  }
  return false;
}

export function archiveFormatLabel(format?: string, isMultiVolume?: boolean): string {
  const f = (format || "").toUpperCase();
  if (!f) return isMultiVolume ? "分卷压缩包" : "压缩包";
  return isMultiVolume ? `${f} 分卷` : f;
}

export function archiveCardFormatText(card: {
  finalPath?: string;
  title?: string;
  format?: string;
}): string {
  const raw = card.finalPath || card.title || "";
  const base = raw.split(/[/\\]/).pop() || raw;
  const lower = base.toLowerCase();
  if (RE_SPLIT_7Z.test(base)) return "7Z 分卷";
  if (RE_SPLIT_ZIP.test(base) || RE_SPLIT_Z.test(base)) return "ZIP 分卷";
  if (RE_RAR_PART.test(base) || RE_RAR_OLD.test(base)) return "RAR 分卷";
  for (const compound of [".tar.gz", ".tar.bz2", ".tar.xz", ".tar.zst"]) {
    if (lower.endsWith(compound)) return compound.slice(1).toUpperCase();
  }
  return (card.format || "").toUpperCase();
}

export function formatEntrySize(entry: Pick<Entry, "kind" | "size">): string {
  if (entry.kind === "directory") return "文件夹";
  if (entry.size < 0) return "未知大小";
  return formatFileSize(entry.size);
}
