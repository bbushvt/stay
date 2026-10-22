import { describe, expect, it } from "vitest";
import { type ClipboardItemLike, decidePaste, encodeImage, encodeInput, pathInput } from "./paste";

const file = (type: string, size: number) => new File([new Uint8Array(size)], "x", { type });
const fileItem = (type: string, size = 10): ClipboardItemLike => ({
  kind: "file",
  type,
  getAsFile: () => file(type, size),
});
const textItem = (type = "text/plain"): ClipboardItemLike => ({ kind: "string", type, getAsFile: () => null });

describe("decidePaste", () => {
  it("leaves text pastes to the terminal", () => {
    expect(decidePaste([textItem()], 1000)).toEqual({ action: "default" });
    expect(decidePaste([], 1000)).toEqual({ action: "default" });
    expect(decidePaste(null, 1000)).toEqual({ action: "default" });
    expect(decidePaste(undefined, 1000)).toEqual({ action: "default" });
  });

  it("leaves non-image files alone", () => {
    expect(decidePaste([fileItem("application/pdf")], 1000)).toEqual({ action: "default" });
  });

  it("uploads an image, even when text accompanies it", () => {
    const d = decidePaste([textItem("text/html"), fileItem("image/png")], 1000);
    expect(d.action).toBe("upload");
    if (d.action === "upload") expect(d.file.type).toBe("image/png");
  });

  it("rejects an image over the server's limit", () => {
    const d = decidePaste([fileItem("image/png", 3 << 20)], 2 << 20);
    expect(d).toEqual({ action: "reject", message: "image is too large (limit 2 MB)" });
  });

  it("does not pre-check size before the limit is known", () => {
    expect(decidePaste([fileItem("image/png", 3 << 20)], 0).action).toBe("upload");
  });

  it("rejects an unreadable image rather than pasting text", () => {
    const item: ClipboardItemLike = { kind: "file", type: "image/png", getAsFile: () => null };
    expect(decidePaste([item], 1000).action).toBe("reject");
  });
});

describe("pathInput", () => {
  it("appends one space and no newline", () => {
    expect(pathInput("/home/u/.stay/paste/a.png")).toBe("/home/u/.stay/paste/a.png ");
  });
  it("quotes paths containing spaces", () => {
    expect(pathInput("/home/my user/a.png")).toBe('"/home/my user/a.png" ');
  });
});

describe("framing", () => {
  it("prefixes input with 0x00", () => {
    expect(Array.from(encodeInput(new Uint8Array([104, 105])))).toEqual([0, 104, 105]);
  });
  it("frames an image as 0x01, mime length, mime, bytes", () => {
    const out = encodeImage("image/png", new Uint8Array([9, 8]));
    expect(Array.from(out)).toEqual([1, 9, ...new TextEncoder().encode("image/png"), 9, 8]);
  });
  it("rejects an empty mime type", () => {
    expect(() => encodeImage("", new Uint8Array())).toThrow();
  });
});
