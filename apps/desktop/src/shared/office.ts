export function officeFormat(name: string) {
  return /\.(docx|pptx|xlsx)$/i.exec(name)?.[1].toLowerCase() as "docx" | "pptx" | "xlsx" | undefined;
}
