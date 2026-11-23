import assert from "node:assert/strict";
import {readFile} from "node:fs/promises";
import test from "node:test";
import ts from "typescript";

const source = await readFile(new URL("../src/app/theme.ts", import.meta.url), "utf8");
const {outputText} = ts.transpileModule(source, {compilerOptions: {module: ts.ModuleKind.ESNext}});
const {parseColorTheme} = await import(`data:text/javascript;base64,${Buffer.from(outputText).toString("base64")}`);

test("saved themes round trip and missing or invalid preferences default to monochrome", () => {
  for (const theme of ["monochrome", "classic", "heroui"]) assert.equal(parseColorTheme(theme), theme);
  for (const value of [null, "", "light", "dark", "old-theme"]) assert.equal(parseColorTheme(value), "monochrome");
});
