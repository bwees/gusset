import type { SidebarsConfig } from "@docusaurus/plugin-content-docs";

const group = (label: string, items: string[], collapsed = false) => ({ type: "category" as const, label, items, collapsed });

const sidebars: SidebarsConfig = {
  docs: [
    group("Start", ["index", "guide/getting-started", "guide/move", "project/template"]),
    group("Concepts", ["guide/application", "guide/processes"]),
    group("HTTP", [
      "guide/routes",
      "guide/input",
      "guide/uploads",
      "guide/output",
      "guide/errors",
      "guide/sign-in",
      "guide/sessions",
      "guide/passwords-and-sessions",
      "guide/api-document",
      "guide/web-application",
      "guide/middleware",
    ]),
    group("Data and background work", ["guide/database", "guide/events", "guide/background-work", "guide/schedules", "guide/live-events"]),
    group("Tests", ["guide/testing", "guide/testing-background-work"]),
    group("Operate", ["guide/configuration", "guide/commands", "operate/deploy", "operate/proxy", "guide/observability", "project/upgrade"]),
    group("Reference", [
      "reference/interfaces",
      "reference/web",
      "reference/background-work",
      "reference/test-kit",
      "reference/variables-and-commands",
      "reference/errors",
      "project/packages",
      "reference/libraries",
    ]),
    group(
      "About gusset",
      [
        "project/decisions",
        "project/build",
        "project/test-list",
        "project/quality",
        "project/agent-guide",
        "project/agent-test",
        "project/releases",
        "project/sync",
      ],
      true,
    ),
  ],
};

export default sidebars;
