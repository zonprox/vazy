import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { getDocumentFormatLabel, isPreviewableDocument } from "../src/lib/doc-preview.ts";

describe("Document preview format detection", () => {
  it("recognizes popular office, PDF, spreadsheet, and plain-text formats", () => {
    for (const file of [
      "contract.pdf",
      "brief.doc",
      "proposal.docx",
      "inventory.xls",
      "budget.xlsx",
      "export.csv",
      "data.tsv",
      "slides.pptx",
      "notes.txt",
      "README.md",
      "config.json",
      "schema.yaml",
    ]) {
      assert.equal(isPreviewableDocument(file), true, `Expected ${file} to be previewable`);
    }
  });

  it("recognizes previewable documents via MIME type when filename lacks extension", () => {
    assert.equal(isPreviewableDocument("document", "application/pdf"), true);
    assert.equal(
      isPreviewableDocument(
        "sheet",
        "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
      ),
      true,
    );
    assert.equal(isPreviewableDocument("raw", "text/csv; charset=utf-8"), true);
    assert.equal(getDocumentFormatLabel("sheet", "application/pdf"), "PDF");
    assert.equal(
      getDocumentFormatLabel(
        "file",
        "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
      ),
      "DOCX",
    );
  });

  it("rejects binary archives, executables, and media streams from inline document preview", () => {
    for (const file of ["archive.zip", "installer.exe", "photo.png", "movie.mp4", "raw.bin"]) {
      assert.equal(isPreviewableDocument(file), false, `Expected ${file} not to be previewable`);
    }
  });
});
