import { execFileSync } from "node:child_process";
import { existsSync, readFileSync, readdirSync, unlinkSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { dirname, join, relative } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const source = fileURLToPath(new URL("../", import.meta.url));
const frontend = join(source, "frontend");
const managerDist = join(frontend, "dist");
const requireFrontend = createRequire(join(frontend, "package.json"));
const { build } = await import(pathToFileURL(requireFrontend.resolve("vite")));

async function buildAssets(configFile, outDir, options = {}) {
  const reportName = "license-report.json";
  await build({
    root: frontend,
    configFile: join(frontend, configFile),
    ...options,
    build: { outDir, license: { fileName: reportName } },
  });
  const reportPath = join(outDir, reportName);
  const entries = readJSON(reportPath);
  unlinkSync(reportPath);
  return entries;
}

function go(...args) {
  return execFileSync("go", args, { cwd: source, encoding: "utf8" }).trim();
}

const notices = new Map();

function addNotice(title, text) {
  notices.set(title, text.replaceAll("\r\n", "\n").trim());
}

function addNoticeFile(title, path) {
  addNotice(title, readFileSync(path, "utf8"));
}

function addGoNotices() {
  const goRoot = go("env", "GOROOT");
  const goTitle = `Go ${go("env", "GOVERSION")}`;
  addNoticeFile(goTitle, join(goRoot, "LICENSE"));
  addNoticeFile(`${goTitle} PATENTS`, join(goRoot, "PATENTS"));

  const format = '{{if .Module}}{{if not .Module.Main}}{{.Module.Path}}@{{.Module.Version}}|{{.Module.Dir}}|{{.Dir}}{{end}}{{else if .Standard}}{{.ImportPath}}||{{.Dir}}{{end}}';
  const dependencies = go("list", "-tags", "production", "-deps", "-f", format, ".");
  const moduleRoots = new Map();
  const directories = new Map();
  for (const record of dependencies.split(/\r?\n/).filter(Boolean)) {
    const [name, moduleRoot, packageDir] = record.split("|");
    const root = moduleRoot || join(goRoot, "src");
    if (!moduleRoot && !name.startsWith("vendor/")) continue;
    if (moduleRoot) moduleRoots.set(root, name);

    for (let directory = packageDir; ; directory = dirname(directory)) {
      const subdir = relative(root, directory).replaceAll("\\", "/");
      const title = moduleRoot
        ? (subdir ? `${name}/${subdir}` : name)
        : `${goTitle}/${subdir}`;
      directories.set(directory, title);
      if (directory === root) break;
      if (directory === dirname(directory)) {
        throw new Error(`Go package ${name} does not reside under its module directory`);
      }
    }
  }

  for (const [directory, title] of directories) {
    const files = readdirSync(directory, { withFileTypes: true });
    const licenseFiles = files.filter((file) =>
      file.isFile() && /^(license|licence|copying|copyright|notice|patents)([._-].+)?$/i.test(file.name),
    );
    if (moduleRoots.has(directory) && !licenseFiles.some((file) => /^(licen[cs]e|copying)/i.test(file.name))) {
      throw new Error(`Missing module license for ${title}`);
    }
    for (const { name } of licenseFiles) {
      addNoticeFile(`${title} ${name}`, join(directory, name));
    }
  }
}

function addFrontendNotices(entries) {
  for (const { name, version, identifier, text } of entries) {
    const title = `${name}@${version}${identifier ? ` (${identifier})` : ""}`;
    if (text) {
      addNotice(title, text);
      continue;
    }
    if (name === "@wailsio/runtime") {
      const wailsModuleDir = go("list", "-m", "-f", "{{.Dir}}", "github.com/wailsapp/wails/v3");
      const wailsVersion = go("list", "-m", "-f", "{{.Version}}", "github.com/wailsapp/wails/v3");
      if (wailsVersion === `v${version}` && identifier === "MIT") {
        // The npm tarball omits LICENSE. Use the matching Wails release.
        addNoticeFile(title, join(wailsModuleDir, "LICENSE"));
        continue;
      }
    }
    if (name === "remark-math" && version === "6.0.0" && identifier === "MIT") {
      // The tarball omits the repository license from its 6.0.0 commit.
      addNoticeFile(title, join(source, "build", "licenses", "remark-math-6.0.0.txt"));
      continue;
    }
    throw new Error(`Missing npm license text for ${title}`);
  }

  // Vite's module preload polyfill is a virtual module, outside the report.
  const viteRoot = dirname(requireFrontend.resolve("vite/package.json"));
  const { version } = readJSON(join(viteRoot, "package.json"));
  addNoticeFile(`Vite@${version} module preload polyfill`, join(viteRoot, "LICENSE.md"));
}

function readJSON(path) {
  return JSON.parse(readFileSync(path, "utf8"));
}

function addFontNotices(entries) {
  // Inter's license accompanies the project-owned webfonts in frontend/public.
  const assetsDir = join(managerDist, "assets");
  const assets = existsSync(assetsDir) ? readdirSync(assetsDir) : [];
  if (assets.some((name) => /^inter-.*\.(woff2?|ttf)$/i.test(name))) {
    addNoticeFile("Inter (SIL OFL 1.1)", join(managerDist, "inter-OFL.txt"));
  }
  if (assets.some((name) => /^katex_.*\.(woff2?|ttf)$/i.test(name))) {
    const katex = entries.find(({ name }) => name === "katex");
    if (katex?.version !== "0.19.1") {
      throw new Error("Check the KaTeX font attribution for the new release before packaging.");
    }
    addNoticeFile(`KaTeX@${katex.version} fonts (SIL OFL 1.1)`, join(source, "build", "licenses", "katex-fonts.txt"));
  }
}

const entries = [
  ...await buildAssets("vite.config.ts", managerDist),
  ...await buildAssets("injection/vite.config.ts", join(frontend, "injection", "dist"), { publicDir: false }),
];

addGoNotices();
addFrontendNotices(entries);
addFontNotices(entries);

const projectLicense = readFileSync(join(source, "..", "LICENSE"), "utf8").trim();
if (!projectLicense) throw new Error("Project LICENSE is empty.");
const heading = "Codex Prompt Enhancer — Third-party licenses and notices";
const sections = [...notices.keys()].sort().map((title) =>
  `${title}\n${"=".repeat(title.length)}\n${notices.get(title)}`,
);
writeFileSync(join(managerDist, "licenses.txt"), [projectLicense, heading, ...sections].join("\n\n") + "\n", "utf8");
