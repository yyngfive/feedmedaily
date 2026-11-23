export type ColorTheme = "monochrome" | "classic" | "heroui";

export const colorThemes: Array<{id: ColorTheme; label: string}> = [
  {id: "monochrome", label: "Black"},
  {id: "classic", label: "Green"},
  {id: "heroui", label: "Blue"},
];

export function parseColorTheme(value: string | null): ColorTheme {
  return value === "classic" || value === "heroui" ? value : "monochrome";
}
