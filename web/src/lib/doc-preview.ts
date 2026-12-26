const PREVIEWABLE_EXTENSIONS = new Set([
  "pdf",
  "doc",
  "docx",
  "xls",
  "xlsx",
  "csv",
  "tsv",
  "pptx",
  "txt",
  "md",
  "markdown",
  "json",
  "jsonl",
  "yaml",
  "yml",
  "xml",
  "svg",
  "html",
  "htm",
  "css",
  "sql",
  "log",
  "go",
  "ts",
  "tsx",
  "js",
  "jsx",
  "py",
  "sh",
  "bash",
  "ini",
  "toml",
  "conf",
]);

const PREVIEWABLE_MIMES = new Set([
  "application/pdf",
  "application/msword",
  "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
  "application/vnd.ms-excel",
  "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
  "application/vnd.openxmlformats-officedocument.presentationml.presentation",
  "text/csv",
  "application/csv",
  "text/tab-separated-values",
  "application/json",
  "application/xml",
  "text/xml",
  "text/markdown",
  "text/plain",
]);

function extractExtension(fileName?: string): string {
  const clean = (fileName ?? "").trim().toLowerCase();
  const lastDot = clean.lastIndexOf(".");
  if (lastDot < 0 || lastDot === clean.length - 1) return "";
  return clean.slice(lastDot + 1);
}

function normalizeMime(mimeType?: string): string {
  const clean = (mimeType ?? "").trim().toLowerCase();
  const semi = clean.indexOf(";");
  return (semi >= 0 ? clean.slice(0, semi) : clean).trim();
}

export function isPreviewableDocument(fileName?: string, mimeType?: string): boolean {
  const ext = extractExtension(fileName);
  if (ext && PREVIEWABLE_EXTENSIONS.has(ext)) return true;
  const mime = normalizeMime(mimeType);
  if (!mime) return false;
  if (PREVIEWABLE_MIMES.has(mime)) return true;
  return mime.startsWith("text/");
}

export function getDocumentFormatLabel(fileName?: string, mimeType?: string): string {
  const ext = extractExtension(fileName);
  if (ext && PREVIEWABLE_EXTENSIONS.has(ext)) {
    return ext.toUpperCase();
  }
  const mime = normalizeMime(mimeType);
  switch (mime) {
    case "application/pdf":
      return "PDF";
    case "application/msword":
      return "DOC";
    case "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
      return "DOCX";
    case "application/vnd.ms-excel":
      return "XLS";
    case "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
      return "XLSX";
    case "application/vnd.openxmlformats-officedocument.presentationml.presentation":
      return "PPTX";
    case "text/csv":
    case "application/csv":
      return "CSV";
    case "text/tab-separated-values":
      return "TSV";
    case "application/json":
      return "JSON";
    case "text/markdown":
      return "MD";
    case "text/plain":
      return "TXT";
    default:
      return "FILE";
  }
}
