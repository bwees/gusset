import type * as Preset from "@docusaurus/preset-classic";
import type { Config } from "@docusaurus/types";
import { themes } from "prism-react-renderer";

const repository = "https://github.com/bwees/gusset";

const config: Config = {
  title: "gusset",
  tagline: "A Go application framework",
  url: "https://bwees.github.io",
  baseUrl: "/",
  onBrokenLinks: "throw",
  onBrokenAnchors: "throw",
  markdown: { mermaid: true, hooks: { onBrokenMarkdownLinks: "throw" } },
  themes: ["@docusaurus/theme-mermaid"],
  presets: [
    [
      "classic",
      {
        docs: { routeBasePath: "/", sidebarPath: "./sidebars.ts", editUrl: `${repository}/edit/main/website/` },
        blog: false,
        theme: { customCss: "./src/css/custom.css" },
      } satisfies Preset.Options,
    ],
  ],
  themeConfig: {
    navbar: { title: "gusset", items: [{ href: repository, label: "GitHub", position: "right" }] },
    prism: { theme: themes.github, darkTheme: themes.dracula, additionalLanguages: ["go", "bash", "sql", "json"] },
  } satisfies Preset.ThemeConfig,
};

export default config;
