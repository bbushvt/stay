// Image paste: decision logic and client→server framing. Mirrors
// internal/server/protocol.go; the frame layout is documented there:
//
//   0x00 | bytes                         terminal input
//   0x01 | mimeLen | mime | image bytes  pasted image (mimeLen is one byte)

const FRAME_INPUT = 0x00;
const FRAME_IMAGE = 0x01;

export function encodeInput(bytes: Uint8Array): Uint8Array<ArrayBuffer> {
  const out = new Uint8Array(1 + bytes.length);
  out[0] = FRAME_INPUT;
  out.set(bytes, 1);
  return out;
}

export function encodeImage(mime: string, data: Uint8Array): Uint8Array<ArrayBuffer> {
  const m = new TextEncoder().encode(mime);
  if (m.length === 0 || m.length > 255) throw new Error("mime type must be 1-255 bytes");
  const out = new Uint8Array(2 + m.length + data.length);
  out[0] = FRAME_IMAGE;
  out[1] = m.length;
  out.set(m, 2);
  out.set(data, 2 + m.length);
  return out;
}

// The subset of DataTransferItem the decision needs.
export type ClipboardItemLike = { kind: string; type: string; getAsFile(): File | null };

export type PasteDecision =
  | { action: "default" } // not an image: let xterm paste text as usual
  | { action: "upload"; file: File }
  | { action: "reject"; message: string }; // an image we won't upload; swallow the paste

// Call synchronously inside the paste event: getAsFile() is only valid there.
export function decidePaste(items: ArrayLike<ClipboardItemLike> | null | undefined, maxBytes: number): PasteDecision {
  const item = Array.from(items ?? []).find((i) => i.kind === "file" && i.type.startsWith("image/"));
  if (!item) return { action: "default" };
  const file = item.getAsFile();
  if (!file) return { action: "reject", message: "could not read the pasted image" };
  if (maxBytes > 0 && file.size > maxBytes) {
    return { action: "reject", message: `image is too large (limit ${Math.floor(maxBytes / (1 << 20))} MB)` };
  }
  return { action: "upload", file };
}

// Text to type into the terminal for an uploaded path: quoted if it contains
// whitespace, then one trailing space and no newline.
export function pathInput(path: string): string {
  return (/\s/.test(path) ? `"${path}"` : path) + " ";
}
