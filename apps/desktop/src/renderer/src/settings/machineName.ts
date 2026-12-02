const MAX_NAME_BYTES = 64;
const utf8Encoder = new TextEncoder();

/** Validates a machine name as hermeshd's machine.ValidateName does: non-empty, no '/', at most 64 UTF-8 bytes. */
export function validateMachineName(s: string): { name: string; error?: "slash" | "tooLong" } {
  const name = s.replace(/[\s\p{Cc}]+/gu, " ").trim();
  if (!name) return { name: "" };
  if (name.includes("/")) return { name: "", error: "slash" };
  if (utf8Encoder.encode(name).length > MAX_NAME_BYTES) return { name: "", error: "tooLong" };
  return { name };
}
