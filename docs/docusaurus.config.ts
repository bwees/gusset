import type * as Preset from "@docusaurus/preset-classic";
import type { Config } from "@docusaurus/types";
import type { PrismTheme } from "prism-react-renderer";

const repository = "https://github.com/bwees/gusset";

const codeTheme: PrismTheme = {
  plain: { color: "var(--ifm-color-content)", backgroundColor: "var(--ifm-code-background)" },
  styles: [
    { types: ["comment", "punctuation", "operator"], style: { color: "var(--code-quiet)" } },
    { types: ["keyword", "builtin", "boolean", "number", "constant"], style: { color: "var(--ifm-color-primary)" } },
    { types: ["string", "char", "attr-value"], style: { color: "var(--code-string)" } },
    { types: ["function", "property", "attr-name", "tag"], style: { color: "var(--code-function)" } },
  ],
};

const config: Config = {
  title: "gusset",
  tagline: "A Go application framework",
  favicon: "img/logo.svg",
  url: "https://bwees.github.io",
  baseUrl: "/gusset/",
  onBrokenLinks: "throw",
  onBrokenAnchors: "throw",
  markdown: { mermaid: true, hooks: { onBrokenMarkdownLinks: "throw" } },
  themes: ["@docusaurus/theme-mermaid"],
  presets: [
    [
      "classic",
      {
        docs: { routeBasePath: "/", sidebarPath: "./sidebars.ts", editUrl: `${repository}/edit/main/docs/` },
        blog: false,
        theme: { customCss: "./src/css/custom.css" },
      } satisfies Preset.Options,
    ],
  ],
  themeConfig: {
    colorMode: { respectPrefersColorScheme: true },
    navbar: { title: "gusset", logo: { src: "img/logo.svg" }, items: [{ href: repository, label: "GitHub", position: "right" }] },
    mermaid: { theme: { light: "base", dark: "base" } },
    prism: { theme: codeTheme, additionalLanguages: ["go", "bash", "sql", "json"] },
  } satisfies Preset.ThemeConfig,
};

export default config;
