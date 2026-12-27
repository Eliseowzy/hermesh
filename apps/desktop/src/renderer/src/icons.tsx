import { useId } from "react";
import {
  isMachineLit,
  machineConnectionState,
  machineDeviceKind,
  machineVisualKind,
  type DeviceKind,
  type MachineConnectionState,
  type MachineDeviceSource,
  type MachineVisualKind,
} from "@hermesh/core";
import { fileAppearance, type FileGlyph } from "@hermesh/her-client";

// Line icons drawn on a 16×16 grid (from the design prototype).

const paths: Record<string, string> = {
  flask: '<path d="M6 1.5h4M6.7 2v4L2 13q-.6 1.5 1 1.5h10q1.6 0 1-1.5L9.3 6V2M5 9h6"/>',
  pilot: '<path d="M2 2l12 6-5.5 1L6 14z"/>',
  arrowD: "<path d=\"M8 2v8M5 7l3 3 3-3M3 11v3h10v-3\"/>",
  grid: "<rect x=\"2.8\" y=\"2.8\" width=\"3.9\" height=\"3.9\" rx=\"1.1\"/><rect x=\"9.3\" y=\"2.8\" width=\"3.9\" height=\"3.9\" rx=\"1.1\"/><rect x=\"2.8\" y=\"9.3\" width=\"3.9\" height=\"3.9\" rx=\"1.1\"/><rect x=\"9.3\" y=\"9.3\" width=\"3.9\" height=\"3.9\" rx=\"1.1\"/>",
  search: "<circle cx=\"7.3\" cy=\"7.3\" r=\"5.3\"/><path d=\"M14 14l-2.9-2.9\"/>",
  menu: "<path d=\"M2.5 4.5h11M2.5 8h11M2.5 11.5h11\"/>",
  // 13 × 11 with a 1 px stroke, every straight line on a 2x screen's pixels.
  sidebar: "<g stroke-width=\"1\"><rect x=\"1.5\" y=\"2.5\" width=\"13\" height=\"11\" rx=\"1.6\"/><path d=\"M5.5 2.5v11\"/></g>",
  panelRight: "<g stroke-width=\"1\"><rect x=\"1.5\" y=\"2.5\" width=\"13\" height=\"11\" rx=\"1.6\"/><path d=\"M10.5 2.5v11\"/></g>",
  power: "<path d=\"M8 2v5.5\"/><path d=\"M4.6 4.2a5 5 0 1 0 6.8 0\"/>",
  gear: "<circle cx=\"8\" cy=\"8\" r=\"2.1\"/><path d=\"M6.86 3.44L7.11 1.66A6.4 6.4 0 0 1 8.89 1.66L9.14 3.44A4.7 4.7 0 0 1 10.42 3.97L11.85 2.89A6.4 6.4 0 0 1 13.11 4.15L12.03 5.58A4.7 4.7 0 0 1 12.56 6.86L14.34 7.11A6.4 6.4 0 0 1 14.34 8.89L12.56 9.14A4.7 4.7 0 0 1 12.03 10.42L13.11 11.85A6.4 6.4 0 0 1 11.85 13.11L10.42 12.03A4.7 4.7 0 0 1 9.14 12.56L8.89 14.34A6.4 6.4 0 0 1 7.11 14.34L6.86 12.56A4.7 4.7 0 0 1 5.58 12.03L4.15 13.11A6.4 6.4 0 0 1 2.89 11.85L3.97 10.42A4.7 4.7 0 0 1 3.44 9.14L1.66 8.89A6.4 6.4 0 0 1 1.66 7.11L3.44 6.86A4.7 4.7 0 0 1 3.97 5.58L2.89 4.15A6.4 6.4 0 0 1 4.15 2.89L5.58 3.97A4.7 4.7 0 0 1 6.86 3.44Z\"/>",
  plus: "<path d=\"M8 3v10M3 8h10\"/>",
  wifiOff: "<path d=\"M1.8 6.2a9 9 0 0 1 3.4-1.9M9.4 4.1a9 9 0 0 1 4.8 2.1M4 8.6a5.8 5.8 0 0 1 2-1.1M6.2 11a2.6 2.6 0 0 1 3.6 0M2.5 2.5l11 11\"/><circle cx=\"8\" cy=\"13\" r=\".5\"/>",
  cloud: "<path d=\"M4.5 12.5h7.25a2.75 2.75 0 0 0 .35-5.48A4 4 0 0 0 4.4 6.6a3 3 0 0 0 .1 5.9z\"/>",
  cloudOff: "<path d=\"M6.1 3.6A3.8 3.8 0 0 1 11.3 6.8h.4a2.4 2.4 0 0 1 1.5 4.3M10.4 12.4H4.6a2.9 2.9 0 0 1-.9-5.7M2.5 2.5l11 11\"/>",
  minus: "<path d=\"M3 8h10\"/>",
  more: "<circle cx=\"3.6\" cy=\"8\" r=\"1.15\" fill=\"currentColor\" stroke=\"none\"/><circle cx=\"8\" cy=\"8\" r=\"1.15\" fill=\"currentColor\" stroke=\"none\"/><circle cx=\"12.4\" cy=\"8\" r=\"1.15\" fill=\"currentColor\" stroke=\"none\"/>",
  x: "<path d=\"M4.3 4.3l7.4 7.4M11.7 4.3l-7.4 7.4\"/>",
  // Two corners pulled apart: to show something larger, over the window.
  // The file panel's tree (docs/session-files.md §3.4), and putting a panel that takes the window back.
  tree: "<path d=\"M3 2.6v8.8c0 .6.4 1 1 1h3\"/><path d=\"M3 5.6h4\"/><rect x=\"7.4\" y=\"3.8\" width=\"6\" height=\"3.6\" rx=\"1\"/><rect x=\"7.4\" y=\"10.6\" width=\"6\" height=\"3.6\" rx=\"1\"/>",
  shrink: "<path d=\"M13.4 2.6L9.2 6.8M9.2 3.2v3.6h3.6M2.6 13.4l4.2-4.2M6.8 12.8V9.2H3.2\"/>",
  expand: "<path d=\"M9.8 2.6h3.6v3.6M6.2 13.4H2.6V9.8M13.4 2.6L9.2 6.8M2.6 13.4l4.2-4.2\"/>",
  arrowDown: "<path d=\"M8 3v10M4.2 9.2L8 13l3.8-3.8\"/>",
  check: "<path d=\"M3.4 8.4l3 3 6.2-6.8\"/>",
  caret: "<path d=\"M4.8 6.4h6.4L8 10z\" fill=\"currentColor\" stroke=\"none\"/>",
  chevD: "<path d=\"M4.5 6.3L8 9.8l3.5-3.5\"/>",
  chevR: "<path d=\"M6.3 4.5L9.8 8l-3.5 3.5\"/>",
  // Up over down: a pop-up button, which opens a menu of choices.
  chevUD: "<path d=\"M5.2 6.2L8 3.5l2.8 2.7M5.2 9.8L8 12.5l2.8-2.7\"/>",
  // Left over right: a button that switches between two states on click.
  swap: "<path d=\"M2.5 4.8h10.5M10.4 2.4L13 4.8l-2.6 2.4M13.5 11.2H3M5.6 8.8L3 11.2l2.6 2.4\"/>",
  stop: "<rect x=\"4.3\" y=\"4.3\" width=\"7.4\" height=\"7.4\" rx=\"1.6\"/>",
  archive: "<rect x=\"2\" y=\"2.8\" width=\"12\" height=\"3.4\" rx=\"1\"/><path d=\"M3.2 6.2v6c0 .7.5 1.2 1.2 1.2h7.2c.7 0 1.2-.5 1.2-1.2v-6M6.4 9h3.2\"/>",
  unarchive: "<rect x=\"2\" y=\"2.8\" width=\"12\" height=\"3.4\" rx=\"1\"/><path d=\"M3.2 6.2v6c0 .7.5 1.2 1.2 1.2h7.2c.7 0 1.2-.5 1.2-1.2v-6M8 11.6V8.2M6.5 9.6L8 8.1l1.5 1.5\"/>",
  // A window with a card floating at its right: the session's info card.
  infoCard: "<rect x=\"1.8\" y=\"2.8\" width=\"12.4\" height=\"10.4\" rx=\"2.4\"/><rect x=\"8.3\" y=\"5.1\" width=\"3.8\" height=\"5.8\" rx=\"1\" fill=\"currentColor\" stroke=\"none\"/>",
  layers: "<path d=\"M8 2.2L1.8 5.2 8 8.2l6.2-3L8 2.2z\"/><path d=\"M1.8 8.4L8 11.4l6.2-3\"/><path d=\"M1.8 11.6L8 14.6l6.2-3\"/>",
  info: "<circle cx=\"8\" cy=\"8\" r=\"6\"/><path d=\"M8 7.3v3.9M8 5v.1\"/>",
  alert: "<circle cx=\"8\" cy=\"8\" r=\"6\"/><path d=\"M8 4.9v3.9M8 11v.1\"/>",
  laptop: "<rect x=\"3\" y=\"3.3\" width=\"10\" height=\"7\" rx=\"1.2\"/><path d=\"M1.4 12.7h13.2\"/>",
  display: "<rect x=\"1.8\" y=\"2.6\" width=\"12.4\" height=\"8.4\" rx=\"1.5\"/><path d=\"M5.4 13.6h5.2M8 11v2.6\"/>",
  phone: "<rect x=\"4.6\" y=\"1.8\" width=\"6.8\" height=\"12.4\" rx=\"1.7\"/><path d=\"M7.2 12h1.6\"/>",
  robot: "<rect x=\"3.2\" y=\"5.2\" width=\"9.6\" height=\"7.6\" rx=\"2\"/><path d=\"M8 5.2V2.6M6.3 9h.1M9.6 9h.1M1.6 8.4v1.6M14.4 8.4v1.6\"/>",
  card: "<rect x=\"2.4\" y=\"3.3\" width=\"11.2\" height=\"9.4\" rx=\"1.4\"/><path d=\"M2.4 6.6h11.2M5 10h2.2\"/>",
  server: "<rect x=\"2.5\" y=\"2.5\" width=\"11\" height=\"4.6\" rx=\"1.2\"/><rect x=\"2.5\" y=\"8.9\" width=\"11\" height=\"4.6\" rx=\"1.2\"/><path d=\"M5 4.8h.1M5 11.2h.1\"/>",
  mini: "<rect x=\"1.8\" y=\"5.2\" width=\"12.4\" height=\"5.6\" rx=\"1.6\"/><path d=\"M4.4 8h.1\"/>",
  folder: "<path d=\"M1.8 4.4c0-.7.5-1.2 1.2-1.2h3l1.4 1.5H13c.7 0 1.2.5 1.2 1.2V12c0 .7-.5 1.2-1.2 1.2H3c-.7 0-1.2-.5-1.2-1.2z\"/>",
  folderOpen: "<path d=\"M1.8 12V4.4c0-.7.5-1.2 1.2-1.2h3l1.4 1.5h4.8c.7 0 1.2.5 1.2 1.2v1.3\"/><path d=\"M1.8 12.1l1.7-4.3c.15-.35.5-.6.9-.6h9.5c.5 0 .85.5.68.95l-1.45 4.15c-.14.4-.5.66-.92.66H2.9c-.6 0-1.1-.38-1.1-.86z\"/>",
  key: "<circle cx=\"5.6\" cy=\"10.4\" r=\"2.8\"/><path d=\"M7.6 8.4L13 3M11 5l1.6 1.6M9.4 6.6l1.3 1.3\"/>",
  person: "<circle cx=\"8\" cy=\"5.5\" r=\"2.6\"/><path d=\"M3 13.6c.6-2.5 2.6-3.8 5-3.8s4.4 1.3 5 3.8\"/>",
  persons: "<circle cx=\"6\" cy=\"5.6\" r=\"2.3\"/><path d=\"M1.8 13.4c.5-2.2 2.2-3.4 4.2-3.4s3.7 1.2 4.2 3.4\"/><circle cx=\"11.2\" cy=\"6.2\" r=\"1.9\"/><path d=\"M11.4 10c1.6.1 2.6 1.1 3 3\"/>",
  terminal: "<rect x=\"1.8\" y=\"2.8\" width=\"12.4\" height=\"10.4\" rx=\"2\"/><path d=\"M4.6 6.3l2 1.7-2 1.7M8.2 10h3.2\"/>",
  mail: "<rect x=\"2\" y=\"3.4\" width=\"12\" height=\"9.2\" rx=\"1.6\"/><path d=\"M2.6 4.4L8 8.6l5.4-4.2\"/>",
  bell: "<path d=\"M4 11V7.3a4 4 0 0 1 8 0V11l1.2 1.3H2.8z\"/><path d=\"M6.6 13.8a1.5 1.5 0 0 0 2.8 0\"/>",
  branch: "<circle cx=\"4.8\" cy=\"3.8\" r=\"1.5\"/><circle cx=\"4.8\" cy=\"12.2\" r=\"1.5\"/><circle cx=\"11.2\" cy=\"5.4\" r=\"1.5\"/><path d=\"M4.8 5.3v5.4M11.2 6.9c0 2.4-2.2 3-6.4 3.7\"/>",
  copy: "<rect x=\"5.2\" y=\"5.2\" width=\"8\" height=\"8\" rx=\"1.6\"/><path d=\"M10.8 5.2V3.8c0-.6-.5-1.1-1.1-1.1H3.9c-.6 0-1.1.5-1.1 1.1v5.8c0 .6.5 1.1 1.1 1.1h1.3\"/>",
  ext: "<path d=\"M6.5 3.2H4c-.7 0-1.2.5-1.2 1.2V12c0 .7.5 1.2 1.2 1.2h7.6c.7 0 1.2-.5 1.2-1.2V9.5M9.3 2.8h3.9v3.9M13.2 2.8L7.5 8.5\"/>",
  read: "<path d=\"M2 3.6c2-.8 4-.8 6 .6 2-1.4 4-1.4 6-.6v9c-2-.8-4-.8-6 .6-2-1.4-4-1.4-6-.6z\"/><path d=\"M8 4.2v9\"/>",
  edit: "<path d=\"M10.6 2.7l2.7 2.7-7.6 7.6-3.2.5.5-3.2z\"/>",
  trash: "<path d=\"M2.8 4.4h10.4M6.2 4.4V3.1c0-.4.3-.7.7-.7h2.2c.4 0 .7.3.7.7v1.3M4 4.4l.6 8.4c.05.7.6 1.2 1.3 1.2h4.2c.7 0 1.25-.5 1.3-1.2l.6-8.4M6.7 7v4.4M9.3 7v4.4\"/>",
  web: "<circle cx=\"8\" cy=\"8\" r=\"6\"/><path d=\"M2 8h12M8 2c-2 2.2-2 9.8 0 12M8 2c2 2.2 2 9.8 0 12\"/>",
  clock: "<circle cx=\"8\" cy=\"8\" r=\"6\"/><path d=\"M8 4.6V8l2.3 1.5\"/>",
  shield: "<path d=\"M8 1.8l5 2v4c0 3-2.2 5.3-5 6.4-2.8-1.1-5-3.4-5-6.4v-4z\"/><path d=\"M5.8 8l1.6 1.6 2.9-3\"/>",
  globe: "<circle cx=\"8\" cy=\"8\" r=\"5.8\"/><path d=\"M2.2 8h11.6M8 2.2c1.7 1.6 2.5 3.6 2.5 5.8S9.7 12.2 8 13.8C6.3 12.2 5.5 10.2 5.5 8S6.3 3.8 8 2.2z\"/>",
  lock: "<rect x=\"3.2\" y=\"7\" width=\"9.6\" height=\"6.8\" rx=\"1.6\"/><path d=\"M5.3 7V5.2a2.7 2.7 0 0 1 5.4 0V7\"/>",
  undo: "<path d=\"M5.5 4L2.8 6.7l2.7 2.7\"/><path d=\"M2.8 6.7h6.7a3.6 3.6 0 0 1 0 7.2H7\"/>",
  // An arrow turning back to what was said: reply.
  reply: "<path d=\"M6.3 4.1L2.8 7.6l3.5 3.5\"/><path d=\"M2.8 7.6h6.3a4.1 4.1 0 0 1 4.1 4.1v1.1\"/>",
  mark: "<path d=\"M9.5 3l3.5 3.5-6 6H3.5V9z\"/><path d=\"M2.5 14h11\"/>",
  devices: "<rect x=\"1.4\" y=\"3.4\" width=\"9\" height=\"6.4\" rx=\"1\"/><path d=\"M.8 12h10.4\"/><rect x=\"11.6\" y=\"5.8\" width=\"3.6\" height=\"7.2\" rx=\".9\"/>",
  // This computer, open to the others: a laptop sending (Settings › Remote Control).
  remote: "<rect x=\"2.6\" y=\"7\" width=\"10.8\" height=\"6.2\" rx=\"1.1\"/><path d=\"M1.2 14.8h13.6\"/><path d=\"M6.1 4.6a2.7 2.7 0 0 1 3.8 0\"/><path d=\"M4.1 2.6a5.5 5.5 0 0 1 7.8 0\"/>",
  // The system share glyph: a box, an arrow out of it (Settings › Sharing).
  share: "<path d=\"M8 1.8v8.2M5.4 4.3 8 1.8l2.6 2.5\"/><path d=\"M5.6 6.6H4.6a1.2 1.2 0 0 0-1.2 1.2v5.2a1.2 1.2 0 0 0 1.2 1.2h6.8a1.2 1.2 0 0 0 1.2-1.2V7.8a1.2 1.2 0 0 0-1.2-1.2h-1\"/>",
  warn: "<path d=\"M8 2.2l6.2 11H1.8z\"/><path d=\"M8 6.4v3.2M8 11.4v.1\"/>",
  q: "<circle cx=\"8\" cy=\"8\" r=\"6\"/><path d=\"M6.3 6.2a1.8 1.8 0 1 1 2.5 1.7c-.5.2-.8.6-.8 1.1v.3M8 11.3v.1\"/>",
  bolt: "<path d=\"M9 1.8L3.6 9h4l-1 5.2L12.4 7h-4z\"/>",
  pause: "<path d=\"M6 3.5v9M10 3.5v9\"/>",
  // A stack of disks: storage.
  disk: "<ellipse cx=\"8\" cy=\"4\" rx=\"5.2\" ry=\"1.9\"/><path d=\"M2.8 4v8c0 1 2.3 1.9 5.2 1.9s5.2-.9 5.2-1.9V4M2.8 8c0 1 2.3 1.9 5.2 1.9s5.2-.9 5.2-1.9\"/>",
  sparkle: "<path d=\"M8 2v3M8 11v3M2 8h3M11 8h3M4 4l2 2M10 10l2 2M4 12l2-2M10 6l2-2\"/>",
  star: "<path d=\"M8 2.1l1.82 3.69 4.08.59-2.95 2.88.7 4.06L8 11.4l-3.65 1.92.7-4.06L2.1 6.38l4.08-.59z\"/>",
  starFill: "<path d=\"M8 2.1l1.82 3.69 4.08.59-2.95 2.88.7 4.06L8 11.4l-3.65 1.92.7-4.06L2.1 6.38l4.08-.59z\" fill=\"currentColor\"/>",
  broom: "<path d=\"M9.3 2.7L6 8.7M4 8.7h5.3l1.4 4.6H2.7z\"/>",
  user: "<circle cx=\"8\" cy=\"8\" r=\"6\"/><circle cx=\"8\" cy=\"6.8\" r=\"2\"/><path d=\"M4.4 12.2c.8-1.4 2-2.1 3.6-2.1s2.8.7 3.6 2.1\"/>",
  wifi: "<path d=\"M1.8 6.2a9 9 0 0 1 12.4 0M4 8.6a5.8 5.8 0 0 1 8 0M6.2 11a2.6 2.6 0 0 1 3.6 0\"/><circle cx=\"8\" cy=\"13\" r=\".5\"/>",
  filter: "<path d=\"M2.5 4.2h11M4.6 8h6.8M6.7 11.8h2.6\"/>",
  // An arrow up beside an arrow down: how the list is grouped and sorted.
  sort: "<path d=\"M5 12.8V3.2M2.4 5.8L5 3.2l2.6 2.6M11 3.2v9.6M8.4 10.2l2.6 2.6 2.6-2.6\"/>",
  chip: "<rect x=\"3.8\" y=\"3.8\" width=\"8.4\" height=\"8.4\" rx=\"1.8\"/><rect x=\"6.4\" y=\"6.4\" width=\"3.2\" height=\"3.2\" rx=\".6\"/><path d=\"M6.2 1.8v2M9.8 1.8v2M6.2 12.2v2M9.8 12.2v2M1.8 6.2h2M1.8 9.8h2M12.2 6.2h2M12.2 9.8h2\"/>",
  gauge: "<path d=\"M2.4 11.6a5.9 5.9 0 1 1 11.2 0\"/><path d=\"M8 10.4l2.8-3.8\"/><circle cx=\"8\" cy=\"10.4\" r=\"1.1\"/>",
  link: "<path d=\"M6.8 9.2a2.6 2.6 0 0 0 3.7 0l2.2-2.2a2.6 2.6 0 0 0-3.7-3.7l-.8.8M9.2 6.8a2.6 2.6 0 0 0-3.7 0L3.3 9a2.6 2.6 0 0 0 3.7 3.7l.8-.8\"/>",
  // A robot's head, with its antenna, ears and eyes: the Her entry.
  her: "<path d=\"M8 2v2.6\"/><rect x=\"2.9\" y=\"4.6\" width=\"10.2\" height=\"8.2\" rx=\"2.3\"/><path d=\"M1.3 7.9v1.7M14.7 7.9v1.7M6.1 7.8v1.7M9.9 7.8v1.7\"/>",
  arrowUp: "<path d=\"M8 13V3M4.2 6.8L8 3l3.8 3.8\"/>",
  arrowUpRight: "<path d=\"M5 11L11 5M6.2 5H11v4.8\"/>",
  chevL: "<path d=\"M9.7 4.5L6.2 8l3.5 3.5\"/>",
  code: "<path d=\"M5.4 4.6L2 8l3.4 3.4M10.6 4.6L14 8l-3.4 3.4\"/>",
  eye: "<path d=\"M1.6 8s2.4-4.4 6.4-4.4S14.4 8 14.4 8 12 12.4 8 12.4 1.6 8 1.6 8z\"/><circle cx=\"8\" cy=\"8\" r=\"1.9\"/>",
  eyeOff: "<path d=\"M6.3 3.8A6 6 0 0 1 8 3.6c4 0 6.4 4.4 6.4 4.4a11 11 0 0 1-1.6 2.1M4.3 4.9C2.6 6 1.6 8 1.6 8s2.4 4.4 6.4 4.4c1.3 0 2.5-.4 3.4-1M6.6 6.6a1.9 1.9 0 0 0 2.8 2.8M2.2 2.2l11.6 11.6\"/>",
  arrowR: "<path d=\"M3 8h10M9.2 4.2L13 8l-3.8 3.8\"/>",
  doc: "<path d=\"M4.2 1.9h5l2.6 2.6v8.6c0 .6-.4 1-1 1H4.2c-.6 0-1-.4-1-1V2.9c0-.6.4-1 1-1z\"/><path d=\"M9.2 1.9v2.6h2.6\"/>",
  // A tray: the files Her sent (docs/her-deliverables.md §3.2).
  tray: "<path d=\"M2 9.4l1.7-5.1c.2-.5.6-.8 1.2-.8h6.2c.5 0 1 .3 1.2.8L14 9.4\"/><path d=\"M2 9.4h3.4l.7 1.8h3.8l.7-1.8H14v2.8c0 .7-.6 1.3-1.3 1.3H3.3c-.7 0-1.3-.6-1.3-1.3z\"/>",
  // A speech bubble: a side chat.
  chat: "<path d=\"M13.8 7.6a5.6 5.6 0 0 1-8 5L2.2 13.8l1.1-3.4a5.6 5.6 0 1 1 10.5-2.8z\"/>",
  // A speech bubble with an arrow in it: go to a message in the conversation.
  bubble: "<path d=\"M13.8 7.6a5.6 5.6 0 0 1-8 5L2.2 13.8l1.1-3.4a5.6 5.6 0 1 1 10.5-2.8z\"/><path d=\"M5.8 7.6h4.2M8.6 5.9l1.7 1.7-1.7 1.7\"/>",
  pin: "<path d=\"M6 2.4h4l-.6 3.4 2 2v1H3.6v-1l2-2z\"/><path d=\"M8 8.8v4.8\"/>",
  pinFill: "<path d=\"M6 2.4h4l-.6 3.4 2 2v1H3.6v-1l2-2z\" fill=\"currentColor\"/><path d=\"M8 8.8v4.8\"/>",
  play: "<path d=\"M5 3.4v9.2L12.4 8z\"/>",
  retry: "<path d=\"M12.8 7.6a4.8 4.8 0 1 1-1.4-3.4\"/><path d=\"M12 2.4v2.8H9.2\"/>",
  // A list with checks: Her's page, its Work tab.
  checklist: "<path d=\"M2.4 4.2l1 1 1.9-2M7.6 4.2h6M2.4 8.6l1 1 1.9-2M7.6 8.6h6M3 12.6h1.6M7.6 12.6h6\"/>",
  // A puzzle piece: Her's page, its Abilities tab.
  puzzle: "<path d=\"M6.4 3.4v-.6a1.6 1.6 0 0 1 3.2 0v.6h2.6c.4 0 .7.3.7.7v2.5h.5a1.6 1.6 0 0 1 0 3.2h-.5v2.5c0 .4-.3.7-.7.7H9.6v-.6a1.6 1.6 0 0 0-3.2 0v.6H3.8c-.4 0-.7-.3-.7-.7V9.8h.5a1.6 1.6 0 0 0 0-3.2h-.5V4.1c0-.4.3-.7.7-.7z\"/>",
  // A brain in two halves: what Her remembers.
  brain: "<path d=\"M8 3.6C7 2.4 4.8 2.7 4.4 4.5 2.9 4.8 2.3 6.5 3.3 7.6c-1 1.1-.4 3.1 1.2 3.3.3 1.9 2.6 2.3 3.5 1.1M8 3.6c1-1.2 3.2-.9 3.6.9 1.5.3 2.1 2 1.1 3.1 1 1.1.4 3.1-1.2 3.3-.3 1.9-2.6 2.3-3.5 1.1M8 3.6V12\"/>",
  // A window with its bar: the browsers Her uses.
  window: "<rect x=\"2\" y=\"3\" width=\"12\" height=\"10\" rx=\"1.6\"/><path d=\"M2 6h12M4 4.6h.1M5.6 4.6h.1\"/>",
  // A pulse: the Progress entry.
  pulse: "<path d=\"M1.8 8.4h2.8l1.9-4.8 3 8.8 1.9-4h2.8\"/>",
  // GitHub Primer Octicon-style repository state glyphs on 16×16.
  gitPushed: "<circle cx=\"4.5\" cy=\"3.8\" r=\"1.55\"/><circle cx=\"4.5\" cy=\"12.2\" r=\"1.55\"/><circle cx=\"11.5\" cy=\"12.2\" r=\"1.55\"/><path d=\"M4.5 5.4v5.2M11.5 10.6V5.6c0-1.1-.9-1.8-2-1.8H8\"/><path d=\"M9.5 2.2L7.8 3.8l1.7 1.6\"/>",
  gitPrDraft: "<circle cx=\"4.5\" cy=\"3.8\" r=\"1.55\"/><circle cx=\"4.5\" cy=\"12.2\" r=\"1.55\"/><circle cx=\"11.5\" cy=\"12.2\" r=\"1.55\"/><path d=\"M4.5 5.4v5.2\"/><circle cx=\"11.5\" cy=\"4.2\" r=\".95\" fill=\"currentColor\" stroke=\"none\"/><circle cx=\"11.5\" cy=\"7.5\" r=\".95\" fill=\"currentColor\" stroke=\"none\"/>",
  gitPrClosed: "<circle cx=\"4.5\" cy=\"3.8\" r=\"1.55\"/><circle cx=\"4.5\" cy=\"12.2\" r=\"1.55\"/><circle cx=\"11.5\" cy=\"12.2\" r=\"1.55\"/><path d=\"M4.5 5.4v5.2M11.5 10.6V7\"/><path d=\"M10 2.7l3 3M13 2.7l-3 3\"/>",
  gitMerged: "<circle cx=\"4.5\" cy=\"3.8\" r=\"1.55\"/><circle cx=\"4.5\" cy=\"12.2\" r=\"1.55\"/><circle cx=\"11.8\" cy=\"8.8\" r=\"1.55\"/><path d=\"M4.5 5.4v5.2M4.5 5.4c0 2.5 2.4 3.4 5.7 3.4\"/>",
  gitUnpushed: "<circle cx=\"8\" cy=\"11.6\" r=\"1.75\"/><path d=\"M3.2 11.6h3M9.8 11.6h3M8 8.2V2.6M5.5 5.1L8 2.6l2.5 2.5\"/>",
  gitDirty: "<rect x=\"2.4\" y=\"2.4\" width=\"11.2\" height=\"11.2\" rx=\"2.4\"/><circle cx=\"8\" cy=\"8\" r=\"2.1\" fill=\"currentColor\" stroke=\"none\"/>",
  gitCommit: "<circle cx=\"8\" cy=\"8\" r=\"2.3\"/><path d=\"M1.8 8h3.9M10.3 8h3.9\"/>",
  diff: "<rect x=\"2.2\" y=\"2.2\" width=\"11.6\" height=\"11.6\" rx=\"2.5\"/><path d=\"M8 4.8v4M6 6.8h4M6 11h4\"/>",
};

export type IconName = keyof typeof paths;

export function Icon({ name, className = "" }: { name: string; className?: string }) {
  return <svg className={`ic ${className}`} viewBox="0 0 16 16" aria-hidden="true" dangerouslySetInnerHTML={{ __html: paths[name] ?? "" }} />;
}

// Official Apple SF Symbols 8.1 master Bezier paths + official OS brand vectors on a 24×24 grid,
// rendered with explicit Lit (powered-on) and Unlit (powered-off) states.
const OFFICIAL_APPLE_PATH =
  "M12.152 6.896c-.948 0-2.415-1.078-3.96-1.04-2.04.027-3.91 1.183-4.961 3.014-2.117 3.675-.546 9.103 1.519 12.09 1.013 1.454 2.208 3.09 3.792 3.039 1.52-.065 2.09-.987 3.935-.987 1.831 0 2.35.987 3.96.948 1.637-.026 2.676-1.48 3.676-2.948 1.156-1.688 1.636-3.325 1.662-3.415-.039-.013-3.182-1.221-3.22-4.857-.026-3.04 2.48-4.494 2.597-4.559-1.429-2.09-3.623-2.324-4.39-2.376-2-.156-3.675 1.09-4.61 1.09zM15.53 3.83c.843-1.012 1.4-2.427 1.245-3.83-1.207.052-2.662.805-3.532 1.818-.78.896-1.454 2.338-1.273 3.714 1.338.104 2.715-.688 3.559-1.701";

const SF_DEVICE_PATHS = {
  mbpScreen:
    "M4.81717 13.6763L4.81717 2.53159C4.81717 1.8993 5.12297 1.58315 5.75737 1.58315L22.3965 1.58315C23.0309 1.58315 23.3471 1.8993 23.3471 2.53159L23.3471 13.6763Z",
  mbpNotch:
    "M11.1298 1.58315L11.3791 1.58315C11.5244 1.58315 11.6074 1.65581 11.6074 1.81971L11.6074 1.93799C11.6074 2.33845 11.8646 2.62063 12.2858 2.62063L15.893 2.62063C16.2914 2.62063 16.5508 2.33845 16.5508 1.93799L16.5508 1.81971C16.5508 1.65581 16.6338 1.58315 16.7873 1.58315L17.0365 1.58315L17.0365 0.779216L11.1298 0.779216Z",
  mbpBody:
    "M0 14.7919C0 15.4017 0.495526 15.8994 1.09496 15.8994L27.0589 15.8994C27.6666 15.8994 28.1539 15.4017 28.1539 14.7919C28.1539 14.1739 27.6666 13.6763 27.0589 13.6763L24.9178 13.6763L24.9178 2.0844C24.9178 0.718314 24.1912 0.0145711 22.8272 0.0145711L5.32666 0.0145711C4.03514 0.0145711 3.23613 0.718314 3.23613 2.0844L3.23613 13.6763L1.09496 13.6763C0.495526 13.6763 0 14.1739 0 14.7919ZM4.81717 13.6763L4.81717 2.53159C4.81717 1.8993 5.12297 1.58315 5.75737 1.58315L22.3965 1.58315C23.0309 1.58315 23.3471 1.8993 23.3471 2.53159L23.3471 13.6763Z",
  studioFill:
    "M3.064 12.96h17.78c2.036 0 3.064-1.009 3.064-3.022V3.022C23.908 1.011 22.88 0 20.844 0H3.064C1.017 0 0 1.007 0 3.022v6.916c0 2.018 1.017 3.022 3.064 3.022m.442-2.976a.673.673 0 0 1-.671-.672V7.709c0-.383.296-.671.671-.661a.645.645 0 0 1 .661.661v1.603a.67.67 0 0 1-.66.672m2.436 0a.666.666 0 0 1-.671-.672V7.709c0-.383.296-.671.671-.661a.645.645 0 0 1 .662.661v1.603a.67.67 0 0 1-.662.672m2.604-.811a.664.664 0 0 1-.661-.661c0-.365.298-.662.66-.662h4.081c.363 0 .662.297.662.662a.664.664 0 0 1-.662.66Zm11.462.524c-.63.012-1.185-.544-1.185-1.173 0-.643.556-1.198 1.185-1.198.63 0 1.164.555 1.164 1.198 0 .63-.533 1.16-1.164 1.173",
  miniM4Fill:
    "M3.047 10.373h19.288c2.034 0 3.036-1.017 3.036-3.005V3.005C25.371 1.017 24.37 0 22.335 0H3.047C1.002 0 0 1.017 0 3.005v4.363c0 1.988 1.002 3.005 3.047 3.005m1.659-4.869v1.41c0 .313-.257.56-.568.56a.55.55 0 0 1-.56-.56v-1.41c0-.323.236-.57.56-.57.31 0 .568.247.568.57m2.748 0v1.41c0 .313-.244.56-.568.56a.553.553 0 0 1-.557-.56v-1.41c0-.323.244-.57.557-.57.324 0 .568.247.568.57m10.343 1.43a.74.74 0 0 1-.747-.734.74.74 0 0 1 .747-.737c.411 0 .745.326.745.737a.737.737 0 0 1-.745.734m3 .26A1 1 0 0 1 19.8 6.2a1 1 0 0 1 .997-.997.995.995 0 1 1 0 1.991",
  imacScreen:
    "M1.99477 12.5793C1.70585 12.5793 1.57069 12.467 1.57069 12.1656L1.57069 2.95306C1.57069 2.51712 1.84061 2.2472 2.27866 2.2472L20.9915 2.2472C21.4295 2.2472 21.6994 2.51712 21.6994 2.95306L21.6994 12.1656C21.6994 12.467 21.5746 12.5793 21.2753 12.5793Z",
  imacBody:
    "M2.25162 16.8844L21.0185 16.8844C22.4221 16.8844 23.2701 16.0363 23.2701 14.6328L23.2701 2.92813C23.2701 1.52667 22.4221 0.67651 21.0185 0.67651L2.25162 0.67651C0.848052 0.67651 0 1.52667 0 2.92813L0 14.6328C0 16.0363 0.848052 16.8844 2.25162 16.8844ZM1.99477 12.5793C1.70585 12.5793 1.57069 12.467 1.57069 12.1656L1.57069 2.95306C1.57069 2.51712 1.84061 2.2472 2.27866 2.2472L20.9915 2.2472C21.4295 2.2472 21.6994 2.51712 21.6994 2.95306L21.6994 12.1656C21.6994 12.467 21.5746 12.5793 21.2753 12.5793ZM8.55293 19.2097L14.7275 19.2097L14.7275 16.7598L8.55293 16.7598ZM8.50038 20.3431L14.7801 20.3431C15.2091 20.3431 15.5675 19.9971 15.5675 19.5578C15.5675 19.1205 15.2091 18.7642 14.7801 18.7642L8.50038 18.7642C8.06102 18.7642 7.70257 19.1205 7.70257 19.5578C7.70257 19.9971 8.06102 20.3431 8.50038 20.3431Z",
  macProFill:
    "M3.064 21.631h14.04c2.036 0 3.074-1.01 3.074-3.022V5.796c0-2.015-1.038-3.033-3.074-3.033H3.064C1.017 2.763 0 3.781 0 5.796v12.813c0 2.015 1.017 3.022 3.064 3.022m5.922-6.036c-.471 0-.797-.436-1.171-.957-.438-.629-.789-1.584-.789-2.503 0-1.487.947-2.259 1.9-2.259.496 0 .907.324 1.222.324.29 0 .762-.349 1.329-.349.218 0 .992.025 1.5.76a1.7 1.7 0 0 0-.811 1.451c0 1.115.982 1.5 1.007 1.513-.013.036-.146.557-.511 1.088-.326.448-.664.932-1.185.932-.507 0-.65-.303-1.244-.303-.558 0-.786.303-1.247.303m1.21-5.806c-.048 0-.083-.008-.098-.033-.012-.013-.012-.062-.012-.123 0-.388.172-.797.39-1.04.289-.305.747-.546 1.121-.558a.5.5 0 0 1 .013.145c0 .388-.158.774-.386 1.065-.254.314-.7.544-1.028.544m-7.57 14.735H6.19a.734.734 0 0 0 .736-.736.735.735 0 0 0-.736-.745H2.626a.735.735 0 0 0-.734.745c0 .408.328.736.734.736m1.043-.789h1.479v-2.928H3.669Zm10.308.789h3.563a.734.734 0 0 0 .736-.736.735.735 0 0 0-.736-.745h-3.563a.74.74 0 0 0 0 1.48m1.043-.789h1.48v-2.928h-1.48ZM3.67 3.538h1.478V.734A.73.73 0 0 0 4.414 0a.73.73 0 0 0-.745.734Zm11.35 0h1.48V.734A.73.73 0 0 0 15.765 0a.73.73 0 0 0-.745.734Z",
  serverRack:
    "M18.014 4.818a1.26 1.26 0 0 0 1.233-1.245c0-.679-.557-1.258-1.233-1.258-.667 0-1.248.579-1.248 1.258 0 .676.581 1.258 1.248 1.245m0 5.408a1.257 1.257 0 0 0 1.233-1.245c0-.679-.557-1.258-1.233-1.258-.667 0-1.248.579-1.248 1.258 0 .677.581 1.258 1.248 1.245m0 5.408a1.26 1.26 0 0 0 1.233-1.245c0-.679-.557-1.258-1.233-1.258-.667 0-1.248.579-1.248 1.258 0 .677.581 1.258 1.248 1.245m4.16-8.611V5.545H.875v1.478Zm0 5.44v-1.478H.875v1.477ZM3.065 17.99h16.89c2.047 0 3.064-1.022 3.064-3.033V3.041c0-2.011-1.017-3.033-3.064-3.033H3.064C1.028.008 0 1.025 0 3.041v11.917c0 2.015 1.028 3.033 3.064 3.033m.025-1.581c-.976 0-1.518-.522-1.518-1.529V3.117c0-1.016.542-1.528 1.518-1.528h16.84c.967 0 1.518.512 1.518 1.528v11.764c0 1.007-.55 1.529-1.517 1.529Z",
};

const BRAND_OS_PATHS = {
  ubuntuCoF:
    "M41.133 110.633c-9.419 0-17.05 7.631-17.05 17.05 0 9.414 7.631 17.046 17.05 17.046 9.415 0 17.046-7.632 17.046-17.046 0-9.419-7.631-17.05-17.046-17.05m121.715 77.478c-8.153 4.71-10.95 15.13-6.24 23.279 4.705 8.154 15.125 10.949 23.279 6.24 8.153-4.705 10.949-15.125 6.24-23.28-4.705-8.148-15.131-10.943-23.279-6.239m-84.686-60.428c0-16.846 8.368-31.73 21.171-40.742L86.87 66.067c-14.914 9.97-26.012 25.204-30.624 43.047 5.382 4.39 8.826 11.075 8.826 18.568 0 7.489-3.444 14.174-8.826 18.565C60.852 164.094 71.95 179.33 86.87 189.3l12.463-20.88c-12.803-9.007-21.171-23.89-21.171-40.737m49.792-49.797c26.013 0 47.355 19.944 49.595 45.38l24.29-.358c-1.194-18.778-9.398-35.636-22.002-48.032-6.482 2.449-13.97 2.074-20.44-1.656-6.483-3.741-10.548-10.052-11.659-16.902a74.3 74.3 0 0 0-19.785-2.69 73.8 73.8 0 0 0-32.819 7.663l11.845 21.227a49.6 49.6 0 0 1 20.975-4.632m0 99.59a49.6 49.6 0 0 1-20.974-4.632l-11.845 21.225a73.7 73.7 0 0 0 32.82 7.671 74 74 0 0 0 19.784-2.697c1.111-6.85 5.177-13.155 11.658-16.902 6.476-3.737 13.959-4.105 20.44-1.656 12.605-12.396 20.808-29.254 22.004-48.032l-24.297-.358c-2.235 25.443-23.576 45.38-49.59 45.38m34.888-110.231c8.154 4.708 18.575 1.92 23.279-6.234 4.71-8.154 1.92-18.575-6.234-23.285-8.154-4.704-18.574-1.91-23.285 6.244-4.703 8.15-1.908 18.57 6.24 23.275",
  debianSwirl:
    "M13.88 12.685c-.4 0 .08.2.601.28.14-.1.27-.22.39-.33a3.001 3.001 0 01-.99.05m2.14-.53c.23-.33.4-.69.47-1.06-.06.27-.2.5-.33.73-.75.47-.07-.27 0-.56-.8 1.01-.11.6-.14.89m.781-2.05c.05-.721-.14-.501-.2-.221.07.04.13.5.2.22M12.38.31c.2.04.45.07.42.12.23-.05.28-.1-.43-.12m.43.12l-.15.03.14-.01V.43m6.633 9.944c.02.64-.2.95-.38 1.5l-.35.181c-.28.54.03.35-.17.78-.44.39-1.34 1.22-1.62 1.301-.201 0 .14-.25.19-.34-.591.4-.481.6-1.371.85l-.03-.06c-2.221 1.04-5.303-1.02-5.253-3.842-.03.17-.07.13-.12.2a3.551 3.552 0 012.001-3.501 3.361 3.362 0 013.732.48 3.341 3.342 0 00-2.721-1.3c-1.18.01-2.281.76-2.651 1.57-.6.38-.67 1.47-.93 1.661-.361 2.601.66 3.722 2.38 5.042.27.19.08.21.12.35a4.702 4.702 0 01-1.53-1.16c.23.33.47.66.8.91-.55-.18-1.27-1.3-1.48-1.35.93 1.66 3.78 2.921 5.261 2.3a6.203 6.203 0 01-2.33-.28c-.33-.16-.77-.51-.7-.57a5.802 5.803 0 005.902-.84c.44-.35.93-.94 1.07-.95-.2.32.04.16-.12.44.44-.72-.2-.3.46-1.24l.24.33c-.09-.6.74-1.321.66-2.262.19-.3.2.3 0 .97.29-.74.08-.85.15-1.46.08.2.18.42.23.63-.18-.7.2-1.2.28-1.6-.09-.05-.28.3-.32-.53 0-.37.1-.2.14-.28-.08-.05-.26-.32-.38-.861.08-.13.22.33.34.34-.08-.42-.2-.75-.2-1.08-.34-.68-.12.1-.4-.3-.34-1.091.3-.25.34-.74.54.77.84 1.96.981 2.46-.1-.6-.28-1.2-.49-1.76.16.07-.26-1.241.21-.37A7.823 7.824 0 0017.702 1.6c.18.17.42.39.33.42-.75-.45-.62-.48-.73-.67-.61-.25-.65.02-1.06 0C15.082.73 14.862.8 13.8.4l.05.23c-.77-.25-.9.1-1.73 0-.05-.04.27-.14.53-.18-.741.1-.701-.14-1.431.03.17-.13.36-.21.55-.32-.6.04-1.44.35-1.18.07C9.6.68 7.847 1.3 6.867 2.22L6.838 2c-.45.54-1.96 1.611-2.08 2.311l-.131.03c-.23.4-.38.85-.57 1.261-.3.52-.45.2-.4.28-.6 1.22-.9 2.251-1.16 3.102.18.27 0 1.65.07 2.76-.3 5.463 3.84 10.776 8.363 12.006.67.23 1.65.23 2.49.25-.99-.28-1.12-.15-2.08-.49-.7-.32-.85-.7-1.34-1.13l.2.35c-.971-.34-.57-.42-1.361-.67l.21-.27c-.31-.03-.83-.53-.97-.81l-.34.01c-.41-.501-.63-.871-.61-1.161l-.111.2c-.13-.21-1.52-1.901-.8-1.511-.13-.12-.31-.2-.5-.55l.14-.17c-.35-.44-.64-1.02-.62-1.2.2.24.32.3.45.33-.88-2.172-.93-.12-1.601-2.202l.15-.02c-.1-.16-.18-.34-.26-.51l.06-.6c-.63-.74-.18-3.102-.09-4.402.07-.54.53-1.1.88-1.981l-.21-.04c.4-.71 2.341-2.872 3.241-2.761.43-.55-.09 0-.18-.14.96-.991 1.26-.7 1.901-.88.7-.401-.6.16-.27-.151 1.2-.3.85-.7 2.421-.85.16.1-.39.14-.52.26 1-.49 3.151-.37 4.562.27 1.63.77 3.461 3.011 3.531 5.132l.08.02c-.04.85.13 1.821-.17 2.711l.2-.42",
  archPeak:
    "M127.976 0c-11.397 27.936-18.27 46.21-30.959 73.315 7.78 8.245 17.329 17.846 32.837 28.69-16.673-6.859-28.045-13.746-36.544-20.892C77.07 114.992 51.63 163.25 0 256c40.579-23.422 72.035-37.863 101.35-43.373a74.3 74.3 0 0 1-1.926-17.378l.049-1.3c.644-25.992 14.168-45.98 30.188-44.624 16.02 1.357 28.473 23.542 27.83 49.535-.122 4.89-.674 9.596-1.638 13.96C184.851 218.49 215.97 232.894 256 256c-7.893-14.529-14.938-27.626-21.666-40.1-10.598-8.212-21.652-18.9-44.2-30.47 15.498 4.025 26.595 8.67 35.244 13.863C156.973 71.958 151.434 55.038 127.976 0",
  nixA:
    "M50.732 43.771L20.525 96.428l-7.052-12.033 8.14-14.103-16.167-.042L2 64.237l3.519-6.15 23.013.073 8.27-14.352zm2.318 42.094l60.409.003-6.827 12.164-16.205-.045 8.047 14.115-3.45 6.01-7.05.008-11.445-20.097-16.483-.034zm35.16-23.074l-30.202-52.66L71.888 10l8.063 14.148 8.12-14.072 6.897.002 3.532 6.143-11.57 20.024 8.213 14.386z",
  nixB:
    "m39.831 65.463 30.202 52.66-13.88.131-8.063-14.148-8.12 14.072-6.897-.002-3.532-6.143 11.57-20.024-8.213-14.386zm35.08-23.207-60.409-.003L21.33 30.09l16.204.045-8.047-14.115 3.45-6.01 7.051-.01 11.444 20.097 16.484.034zm2.357 42.216 30.207-52.658 7.052 12.034-8.141 14.102 16.168.043L126 64.006l-3.519 6.15-23.013-.073-8.27 14.352z",
  win11: "M0 0h121.329v121.329H0zm134.671 0H256v121.329H134.671zM0 134.671h121.329V256H0zm134.671 0H256V256H134.671z",
};

function AppleMark({ cx, cy, height, fill, fillOpacity }: { cx: number; cy: number; height: number; fill: string; fillOpacity?: number }) {
  const s = +(height / 24).toFixed(5);
  const tx = +(cx - 12.1 * s).toFixed(3);
  const ty = +(cy - 12.0 * s).toFixed(3);
  return (
    <g transform={`translate(${tx} ${ty}) scale(${s})`}>
      <path d={OFFICIAL_APPLE_PATH} fill={fill} fillOpacity={fillOpacity} stroke="none" />
    </g>
  );
}

export function DeviceIcon({
  machine,
  kind: explicitKind,
  visualKind: explicitVisualKind,
  lit: explicitLit,
  className = "",
}: {
  machine?: MachineDeviceSource;
  kind?: DeviceKind;
  visualKind?: MachineVisualKind;
  lit?: boolean;
  className?: string;
}) {
  const rawId = useId();
  const gid = rawId.replace(/[^a-zA-Z0-9_-]/g, "");
  const kind = explicitKind ?? machineDeviceKind(machine);
  const vKind: MachineVisualKind = explicitVisualKind ?? (explicitKind ? explicitKind : machineVisualKind(machine));
  const isLit = explicitLit ?? (machine ? isMachineLit(machineConnectionState(machine)) : true);

  const metalId = `${gid}-m`;
  const scrId = `${gid}-s`;

  const metalDefs = isLit ? (
    <linearGradient id={metalId} x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" style={{ stopColor: "var(--env-metal-hi)" }} />
      <stop offset="52%" style={{ stopColor: "var(--env-metal-mid)" }} />
      <stop offset="100%" style={{ stopColor: "var(--env-metal-lo)" }} />
    </linearGradient>
  ) : (
    <linearGradient id={metalId} x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" style={{ stopColor: "var(--env-unlit-hi)" }} />
      <stop offset="100%" style={{ stopColor: "var(--env-unlit-lo)" }} />
    </linearGradient>
  );

  const metalFill = `url(#${metalId})`;
  const metalRim = isLit ? "var(--env-metal-rim)" : "var(--env-unlit-rim)";

  return (
    <svg
      className={`ic dev-ic ${className}`.trim()}
      data-device-kind={kind}
      data-visual-kind={vKind}
      data-lit={isLit ? "true" : "false"}
      viewBox="0 0 24 24"
      aria-hidden="true"
    >
      {vKind === "macbook" && (
        <>
          <defs>
            {metalDefs}
            {isLit ? (
              <linearGradient id={scrId} x1="0" y1="0" x2="1" y2="1">
                <stop offset="0%" stopColor="#38bdf8" />
                <stop offset="48%" stopColor="#6366f1" />
                <stop offset="82%" stopColor="#a855f7" />
                <stop offset="100%" stopColor="#fb7185" />
              </linearGradient>
            ) : (
              <linearGradient id={scrId} x1="0" y1="0" x2="0" y2="1">
                <stop offset="0%" style={{ stopColor: "var(--env-screen-off-hi)" }} />
                <stop offset="100%" style={{ stopColor: "var(--env-screen-off-lo)" }} />
              </linearGradient>
            )}
          </defs>
          <g transform="translate(1.7 5.95) scale(0.73169)">
            <rect x="4.1" y="0.9" width="19.9" height="13.2" rx="1.2" fill={isLit ? "#0e121a" : "var(--env-unlit-well)"} stroke="none" />
            <path d={SF_DEVICE_PATHS.mbpScreen} fill={`url(#${scrId})`} stroke="none" />
            <path
              d={isLit ? "M4.82 2.1h9.6l-4.2 11.58H4.82z" : "M4.82 2.1h6.5l-3.0 11.58H4.82z"}
              fill="#fff"
              fillOpacity={isLit ? 0.18 : 0.04}
              stroke="none"
            />
            <path d={SF_DEVICE_PATHS.mbpNotch} fill={isLit ? "#0e121a" : "var(--env-screen-off-lo)"} stroke="none" />
            <path d={SF_DEVICE_PATHS.mbpBody} fill={metalFill} stroke={metalRim} strokeWidth="0.35" />
          </g>
          {isLit && <AppleMark cx={12} cy={11.85} height={3.55} fill="#ffffff" fillOpacity={0.9} />}
        </>
      )}

      {vKind === "mac_studio" && (
        <>
          <defs>{metalDefs}</defs>
          <rect x="6.5" y="16.55" width="11" height="1.4" rx="0.55" fill={isLit ? "var(--env-foot-fill)" : "var(--env-unlit-well)"} stroke="none" />
          <rect x="4.1" y="11.3" width="15.8" height="4.4" rx="1.2" fill={isLit ? "var(--env-port-well)" : "var(--env-unlit-well)"} stroke="none" />
          <g transform="translate(2.4 6.5) scale(0.80308)">
            <path d={SF_DEVICE_PATHS.studioFill} fill={metalFill} stroke={metalRim} strokeWidth="0.35" />
          </g>
          <AppleMark cx={12} cy={9.8} height={3.45} fill={isLit ? "var(--env-apple-etch)" : "var(--env-unlit-etch)"} fillOpacity={isLit ? 0.82 : 0.52} />
          {isLit ? (
            <>
              <circle cx="18.27" cy="13.56" r="1.65" fill="#30d158" fillOpacity={0.34} stroke="none" />
              <circle cx="18.27" cy="13.56" r="0.82" fill="#ffffff" stroke="none" />
            </>
          ) : (
            <circle cx="18.27" cy="13.56" r="0.72" fill="var(--env-screen-off-lo)" stroke="none" />
          )}
        </>
      )}

      {vKind === "mac_mini" && (
        <>
          <defs>{metalDefs}</defs>
          <rect x="6.6" y="15.45" width="10.8" height="1.35" rx="0.55" fill={isLit ? "var(--env-foot-fill)" : "var(--env-unlit-well)"} stroke="none" />
          <rect x="4" y="10.6" width="16" height="3.8" rx="1" fill={isLit ? "var(--env-port-well)" : "var(--env-unlit-well)"} stroke="none" />
          <g transform="translate(2.1 7.75) scale(0.78042)">
            <path d={SF_DEVICE_PATHS.miniM4Fill} fill={metalFill} stroke={metalRim} strokeWidth="0.35" />
          </g>
          <AppleMark cx={11.55} cy={11.82} height={3.05} fill={isLit ? "var(--env-apple-etch)" : "var(--env-unlit-etch)"} fillOpacity={isLit ? 0.82 : 0.52} />
          {isLit ? (
            <>
              <circle cx="18.33" cy="12.59" r="1.5" fill="#30d158" fillOpacity={0.34} stroke="none" />
              <circle cx="18.33" cy="12.59" r="0.76" fill="#ffffff" stroke="none" />
            </>
          ) : (
            <circle cx="18.33" cy="12.59" r="0.68" fill="var(--env-screen-off-lo)" stroke="none" />
          )}
        </>
      )}

      {vKind === "imac" && (
        <>
          <defs>
            {metalDefs}
            {isLit ? (
              <linearGradient id={scrId} x1="0" y1="0" x2="1" y2="1">
                <stop offset="0%" stopColor="#22d3ee" />
                <stop offset="50%" stopColor="#3b82f6" />
                <stop offset="100%" stopColor="#8b5cf6" />
              </linearGradient>
            ) : (
              <linearGradient id={scrId} x1="0" y1="0" x2="0" y2="1">
                <stop offset="0%" style={{ stopColor: "var(--env-screen-off-hi)" }} />
                <stop offset="100%" style={{ stopColor: "var(--env-screen-off-lo)" }} />
              </linearGradient>
            )}
          </defs>
          <g transform="translate(2.3 3.52) scale(0.83369)">
            <path d={SF_DEVICE_PATHS.imacScreen} fill={`url(#${scrId})`} stroke="none" />
            <path
              d={isLit ? "M1.6 2.25h9.5L6.8 12.58H1.6z" : "M1.6 2.25h6.5L4.6 12.58H1.6z"}
              fill="#fff"
              fillOpacity={isLit ? 0.18 : 0.04}
              stroke="none"
            />
            <path d={SF_DEVICE_PATHS.imacBody} fill={metalFill} stroke={metalRim} strokeWidth="0.32" />
          </g>
          <AppleMark cx={12} cy={15.78} height={2.35} fill={isLit ? "var(--env-apple-etch)" : "var(--env-unlit-etch)"} fillOpacity={isLit ? 0.82 : 0.48} />
        </>
      )}

      {vKind === "mac_pro" && (
        <>
          <defs>{metalDefs}</defs>
          <rect x="6.5" y="6.8" width="11" height="10.2" rx="1.5" fill={isLit ? "var(--env-port-well)" : "var(--env-unlit-well)"} stroke="none" />
          <g transform="translate(4.286 2.2) scale(0.76455)">
            <path d={SF_DEVICE_PATHS.macProFill} fill={metalFill} stroke={metalRim} strokeWidth="0.35" />
          </g>
          {isLit && <circle cx="16.35" cy="6.45" r="0.68" fill="#30d158" stroke="none" />}
        </>
      )}

      {vKind === "linux_ubuntu" && (
        <>
          <defs>
            {isLit ? (
              <linearGradient id={scrId} x1="0" y1="0" x2="1" y2="1">
                <stop offset="0%" stopColor="#ff6633" />
                <stop offset="100%" stopColor="#dd4814" />
              </linearGradient>
            ) : (
              metalDefs
            )}
          </defs>
          <circle cx="12" cy="12" r="9.4" fill={isLit ? `url(#${scrId})` : metalFill} stroke="none" />
          <g transform="translate(2.6 2.6) scale(0.07344)">
            <path d={BRAND_OS_PATHS.ubuntuCoF} fill={isLit ? "#ffffff" : "var(--env-unlit-etch)"} fillOpacity={isLit ? 1 : 0.68} stroke="none" />
          </g>
        </>
      )}

      {vKind === "linux_debian" && (
        <>
          <defs>
            {isLit ? (
              <linearGradient id={scrId} x1="0" y1="0" x2="1" y2="1">
                <stop offset="0%" stopColor="#e11d48" />
                <stop offset="100%" stopColor="#a80030" />
              </linearGradient>
            ) : (
              metalDefs
            )}
          </defs>
          <circle cx="12" cy="12" r="9.4" fill={isLit ? `url(#${scrId})` : metalFill} stroke="none" />
          <g transform="translate(4.4 4.2) scale(0.64)">
            <path d={BRAND_OS_PATHS.debianSwirl} fill={isLit ? "#ffffff" : "var(--env-unlit-etch)"} fillOpacity={isLit ? 1 : 0.7} stroke="none" />
          </g>
        </>
      )}

      {vKind === "linux_arch" && (
        <>
          <defs>
            {isLit ? (
              <linearGradient id={scrId} x1="0" y1="0" x2="0.8" y2="1">
                <stop offset="0%" stopColor="#38bdf8" />
                <stop offset="100%" stopColor="#1793d1" />
              </linearGradient>
            ) : (
              metalDefs
            )}
          </defs>
          <g transform="translate(2.6 2.6) scale(0.07344)">
            <path d={BRAND_OS_PATHS.archPeak} fill={isLit ? `url(#${scrId})` : metalFill} stroke="none" />
          </g>
        </>
      )}

      {vKind === "linux_nixos" && (
        <g transform="translate(2.2 2.2) scale(0.15313)">
          <path d={BRAND_OS_PATHS.nixA} fill={isLit ? "#7ebae4" : "var(--env-unlit-hi)"} fillRule="evenodd" stroke="none" />
          <path d={BRAND_OS_PATHS.nixB} fill={isLit ? "#5277c3" : "var(--env-unlit-lo)"} fillRule="evenodd" stroke="none" />
        </g>
      )}

      {vKind === "linux" && (
        <>
          <defs>{metalDefs}</defs>
          <rect x="3.5" y="5.5" width="17" height="13" rx="2.1" fill={isLit ? "var(--env-port-well)" : "var(--env-unlit-well)"} stroke="none" />
          <g transform="translate(2.6 4.65) scale(0.81675)">
            <path d={SF_DEVICE_PATHS.serverRack} fill={metalFill} stroke="none" />
          </g>
          {isLit ? (
            <>
              <circle cx="17.31" cy="7.57" r="0.88" fill="#30d158" stroke="none" />
              <circle cx="17.31" cy="11.99" r="0.88" fill="#30d158" stroke="none" />
              <circle cx="17.31" cy="16.41" r="0.88" fill="#38bdf8" stroke="none" />
            </>
          ) : (
            <>
              <circle cx="17.31" cy="7.57" r="0.78" fill="var(--env-screen-off-lo)" stroke="none" />
              <circle cx="17.31" cy="11.99" r="0.78" fill="var(--env-screen-off-lo)" stroke="none" />
              <circle cx="17.31" cy="16.41" r="0.78" fill="var(--env-screen-off-lo)" stroke="none" />
            </>
          )}
        </>
      )}

      {vKind === "windows" && (
        <>
          <defs>
            {isLit ? (
              <linearGradient id={scrId} x1="0" y1="0" x2="1" y2="1">
                <stop offset="0%" stopColor="#4cc2ff" />
                <stop offset="52%" stopColor="#0078d4" />
                <stop offset="100%" stopColor="#005fb8" />
              </linearGradient>
            ) : (
              metalDefs
            )}
          </defs>
          <g transform="translate(3.2 3.2) scale(0.06875)">
            <path d={BRAND_OS_PATHS.win11} fill={isLit ? `url(#${scrId})` : metalFill} stroke="none" />
          </g>
        </>
      )}
    </svg>
  );
}

/** Unified environment hardware badge with Lit/Unlit craft artwork and bottom-right corner status dot. */
export function EnvironmentBadge({
  machine,
  state: explicitState,
  size = "md",
  tiled = false,
  showDot = true,
  className = "",
}: {
  machine?: MachineDeviceSource;
  state?: MachineConnectionState;
  size?: "sm" | "md" | "lg" | "xl";
  tiled?: boolean;
  showDot?: boolean;
  className?: string;
}) {
  const st = explicitState ?? machineConnectionState(machine);
  const lit = isMachineLit(st);
  const standby = st === "connecting" || st === "paused";
  return (
    <span
      className={`env-badge env-${size} ${tiled ? "tiled" : ""} ${showDot ? "has-dot" : ""} ${lit ? "is-lit" : "is-unlit"} ${standby ? "st-standby" : ""} ${className}`.trim()}
      data-env-state={st}
      data-env-lit={lit ? "true" : "false"}
    >
      <span className="env-badge-body">
        <DeviceIcon machine={machine} lit={lit} className="env-dev-art" />
      </span>
      {showDot && <i className={`env-st-dot ${st}`} aria-hidden="true" />}
    </span>
  );
}

// Scheme A semantic file & directory icons drawn on a 20×20 grid.
const fileGlyphs: Record<FileGlyph | "folderOpen", string> = {
  folder: `<path fill="currentColor" stroke="none" d="M2.2 5.4A2.2 2.2 0 0 1 4.4 3.2h3.35c.58 0 1.14.23 1.55.64l1.02 1.02c.2.2.47.31.75.31h4.53a2.2 2.2 0 0 1 2.2 2.2v7.23a2.2 2.2 0 0 1-2.2 2.2H4.4a2.2 2.2 0 0 1-2.2-2.2V5.4Z"/>`,
  folderOpen: `<path fill="currentColor" stroke="none" opacity=".42" d="M2.2 5.4A2.2 2.2 0 0 1 4.4 3.2h3.35c.58 0 1.14.23 1.55.64l1.02 1.02c.2.2.47.31.75.31h4.53a2.2 2.2 0 0 1 2.2 2.2v1.6H2.2V5.4Z"/><path fill="currentColor" stroke="none" d="M2.1 8.8A1.6 1.6 0 0 1 3.68 7.5h12.64a1.6 1.6 0 0 1 1.56 1.96l-1.15 5.6a2 2 0 0 1-1.96 1.6H4.23a2 2 0 0 1-1.96-1.6L1.7 9.46a1.6 1.6 0 0 1 .4-.66Z"/>`,
  folderTest: `<path fill="currentColor" fill-rule="evenodd" stroke="none" d="M2.2 5.4A2.2 2.2 0 0 1 4.4 3.2h3.35c.58 0 1.14.23 1.55.64l1.02 1.02c.2.2.47.31.75.31h4.53a2.2 2.2 0 0 1 2.2 2.2v7.23a2.2 2.2 0 0 1-2.2 2.2H4.4a2.2 2.2 0 0 1-2.2-2.2V5.4Zm11.17 4.58a.8.8 0 0 0-1.14-1.12L9.2 11.98l-1.23-1.24a.8.8 0 0 0-1.14 1.12l1.8 1.8a.8.8 0 0 0 1.14 0l3.6-3.68Z"/>`,
  go: `<path d="M6.8 6.5 3.2 10l3.6 3.5M13.2 6.5 16.8 10l-3.6 3.5"/><circle cx="10" cy="10" r="1.35" fill="currentColor" stroke="none"/>`,
  test: `<path d="M8 3.2h4M8.8 3.2v4.1L5.1 14a1.8 1.8 0 0 0 1.57 2.68h6.66A1.8 1.8 0 0 0 14.9 14l-3.7-6.7V3.2"/><path d="M6.7 12.2h6.6"/>`,
  swift: `<path fill="currentColor" stroke="none" d="M15.4 12.8c.2-.9.1-2-.4-3.1-.8-1.8-2.3-3.5-4.3-4.6 1 1.6 1.5 3.2 1.4 4.5-1.4-1-3.2-2.4-4.7-4-.5.9-.5 2.1.1 3.3-1.2-.6-2.3-1.5-3.2-2.5-.2 1.7.7 3.6 2.5 4.8.9.6 1.9 1 2.9 1.1-1.2.7-2.8.8-4.5.2 1.5 1.8 3.9 2.7 6.3 2.5 1.5-.1 2.9-.7 3.9-1.7.8.2 1.6.5 2.1 1-.1-.9-.5-1.6-1.1-2.1-.3.2-.6.4-1 .6Z"/>`,
  code: `<path d="M6.8 6.2 3 10l3.8 3.8M13.2 6.2 17 10l-3.8 3.8M11.2 4.5 8.8 15.5"/>`,
  braces: `<path d="M7.2 4C5.6 4 5 4.8 5 6.2v2c0 .9-.6 1.5-1.5 1.8.9.3 1.5.9 1.5 1.8v2C5 15.2 5.6 16 7.2 16M12.8 4c1.6 0 2.2.8 2.2 2.2v2c0 .9.6 1.5 1.5 1.8-.9.3-1.5.9-1.5 1.8v2c0 1.4-.6 2.2-2.2 2.2"/>`,
  sliders: `<path d="M4 6h1.8M9.2 6H16M4 10h7.3M14.7 10H16M4 14h2.8M10.2 14H16"/><circle cx="7.5" cy="6" r="1.7"/><circle cx="13" cy="10" r="1.7"/><circle cx="8.5" cy="14" r="1.7"/>`,
  markdown: `<rect x="2.6" y="4.5" width="14.8" height="11" rx="2.2"/><path d="M5.6 12.6V7.4l2.2 2.7L10 7.4v5.2M13.8 7.5v5m0 0-1.8-1.9m1.8 1.9 1.8-1.9"/>`,
  page: `<circle cx="10" cy="10" r="6.8"/><path d="M3.4 10h13.2M10 3.2c1.9 1.9 2.9 4.3 2.9 6.8S11.9 14.9 10 16.8C8.1 14.9 7.1 12.5 7.1 10S8.1 5.1 10 3.2Z"/>`,
  terminal: `<rect x="2.8" y="4" width="14.4" height="12" rx="2.4"/><path d="m6.2 8 2.4 2.1-2.4 2.1M10.4 12.2h3.2"/>`,
  cube: `<path d="M10 2.8 16.4 6.4v7.2L10 17.2 3.6 13.6V6.4L10 2.8Z"/><path d="M3.6 6.4 10 10l6.4-3.6M10 10v7.2"/>`,
  lock: `<rect x="4.5" y="9" width="11" height="7.5" rx="2"/><path d="M7 9V6.6a3 3 0 0 1 6 0V9"/>`,
  git: `<circle cx="6.2" cy="5.5" r="1.8"/><circle cx="6.2" cy="14.5" r="1.8"/><circle cx="13.8" cy="8.5" r="1.8"/><path d="M6.2 7.3v5.4M13.8 10.3c0 2.2-1.8 2.8-7.6 2.8"/>`,
  image: `<rect x="3" y="3.8" width="14" height="12.4" rx="2.3"/><circle cx="7.4" cy="7.8" r="1.3" fill="currentColor" stroke="none"/><path d="m4.2 14.5 4.2-4.1 3 2.9 2.2-2 2.4 3.2"/>`,
  pdf: `<path d="M5.2 2.8h6.3l3.9 3.9v10.5H5.2a1.6 1.6 0 0 1-1.6-1.6V4.4c0-.9.7-1.6 1.6-1.6Z"/><path d="M11.3 2.9V7h4"/><path d="M6.8 12.6h6.4M6.8 10h3"/>`,
  doc: `<path d="M5.4 2.8h6l4 4v10.4H5.4a1.6 1.6 0 0 1-1.6-1.6V4.4c0-.9.7-1.6 1.6-1.6Z"/><path d="M11.2 2.9V7h4.1"/>`,
};

export function FileIcon({ name, dir = false, open = false, className = "" }: { name: string; dir?: boolean; open?: boolean; className?: string }) {
  const v = fileAppearance(name, dir);
  const key = dir && open ? "folderOpen" : v.glyph;
  return (
    <svg
      className={`ic fic ${className}`}
      data-tone={v.tone}
      viewBox="0 0 20 20"
      aria-hidden="true"
      dangerouslySetInnerHTML={{ __html: fileGlyphs[key] }}
    />
  );
}
