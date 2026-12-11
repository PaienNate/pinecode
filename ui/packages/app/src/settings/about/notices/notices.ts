import apache from "./apache-2.0.txt?raw"
import coddyAgentLicense from "./coddy-agent-mit.txt?raw"
import dshBalanceLicense from "./dsh-balance-inquiry-mit.txt?raw"
import oflLicense from "./fonts/OFL-1.1.txt?raw"
import modelsDevLicense from "./models-dev-mit.txt?raw"
import nerdFontsLicenses from "./nerd-fonts-licenses.txt?raw"
import nerdFontsNotice from "./nerd-fonts-notice.txt?raw"
import ohMyPiLicense from "./oh-my-pi-mit.txt?raw"
import opencodeLicense from "./opencode-mit.txt?raw"

/**
 * Third-party software that ships inside the app, with the attribution its license asks redistributions to carry.
 * Notices and license texts are reproduced verbatim from each project, so they are not translated.
 */
export const notices = [
  {
    name: "OpenCode",
    detail: "Web workbench UI, SolidJS components, session timeline & client primitives",
    detailKey: undefined,
    url: "https://github.com/anomalyco/opencode",
    license: "MIT License",
    notice: "Copyright (c) 2025-2026 Anomaly Innovations, Inc. and OpenCode contributors",
    text: opencodeLicense.trim(),
  },
  {
    name: "Coddy Agent",
    detail: "Go agent loop, provider adapters, ACP integration & usage statistics engine",
    detailKey: undefined,
    url: undefined,
    license: "MIT License",
    notice: "Copyright (c) 2026 Pavel Rykov",
    text: coddyAgentLicense.trim(),
  },
  {
    name: "oh-my-pi",
    detail: "hashline content-hash file editing & prewalk planning-to-implementation handoff",
    detailKey: undefined,
    url: "https://github.com/can1357/oh-my-pi",
    license: "MIT License",
    notice: [
      "Copyright (c) 2025 Mario Zechner",
      "Copyright (c) 2025-2026 Can Bölük",
      "Copyright (c) 2026 Stencil Labs, Inc.",
    ].join("\n"),
    text: ohMyPiLicense.trim(),
  },
  {
    name: "dsh-balance-inquiry",
    detail: "Multi-provider account balance and subscription quota inquiry adapters",
    detailKey: undefined,
    url: "https://github.com/Deanyu148/dsh-balance-inquiry",
    license: "MIT License",
    notice: "Copyright (c) Deanyu148 and dsh-balance-inquiry contributors",
    text: dshBalanceLicense.trim(),
  },
  {
    name: "models.dev",
    detail: "Model specifications catalog (context windows, multimodal capabilities & pricing)",
    detailKey: undefined,
    url: "https://models.dev",
    license: "MIT License",
    notice: "Copyright (c) 2025-2026 models.dev contributors (Anomaly Innovations, Inc.)",
    text: modelsDevLicense.trim(),
  },
  {
    name: "OpenMono",
    detail: undefined,
    detailKey: "settings.about.notices.openMono" as const,
    // The font has no public page to link to yet.
    url: undefined,
    license: "SIL Open Font License 1.1",
    // The copyright lines of public/assets/OpenMono-OFL.txt; script/openmono.py fails when they differ.
    notice: [
      "Copyright (c) 2015-2026, Renzhi Li (aka. Belleve Invis, belleve@typeof.net)",
      "Copyright (c) 2025, Ahmed Hatem (https://github.com/ahatem).",
      "Copyright (c) 2026, Anomaly.",
    ].join("\n"),
    text: oflLicense.trim(),
  },
  {
    name: "Nerd Fonts",
    detail: undefined,
    detailKey: "settings.about.notices.nerdFonts" as const,
    url: "https://github.com/ryanoasis/nerd-fonts",
    license: "MIT, CC BY 4.0, Apache License 2.0, SIL Open Font License 1.1, The Unlicense",
    notice: nerdFontsNotice.trim(),
    // Each set's license file from its own repository, with the commit it came from. Material Design Icons names the
    // Apache License 2.0 without its text.
    text: `${nerdFontsLicenses.trim()}\n\n${apache}`,
  },
]
