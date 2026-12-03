import assert from "node:assert/strict";
import { readdir, readFile } from "node:fs/promises";
import test from "node:test";
import ts from "typescript";

test("the core has only relative imports, no runtime-specific globals or dependencies", async () => {
  const root = new URL("../src/", import.meta.url);
  for (const file of await readdir(root)) {
    if (!file.endsWith(".ts")) continue;
    const text = await readFile(new URL(file, root), "utf8");
    const ast = ts.createSourceFile(file, text, ts.ScriptTarget.Latest, true);
    function visit(node) {
      if (ts.isImportDeclaration(node) || ts.isExportDeclaration(node)) {
        if (node.moduleSpecifier)
          assert.ok(
            node.moduleSpecifier.text.startsWith("./"),
            `${file}: non-relative import`,
          );
      }
      if (ts.isIdentifier(node))
        assert.ok(
          !["process", "Bun", "Deno", "require"].includes(node.text),
          `${file}: runtime-specific global`,
        );
      ts.forEachChild(node, visit);
    }
    visit(ast);
  }
  const pkg = JSON.parse(
    await readFile(new URL("../package.json", import.meta.url), "utf8"),
  );
  assert.equal(Object.keys(pkg.dependencies ?? {}).length, 0);
});
