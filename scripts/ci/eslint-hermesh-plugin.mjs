// Repository-specific ESLint rules proven against real historical Hermesh defects.
const TECH_PLACEHOLDER_RE = /^(?:https?:\/\/|socks5h?:\/\/|localhost\b|127\.0\.0\.1|[A-Z0-9]+(?:-[A-Z0-9]+)+|[\w.-]+\.(?:com|io|org|net|local)\b|⌘|⇧|⌥|⌃)/;

function hasPrecedingAwaitInFunction(node) {
  let fn = node.parent;
  while (fn && fn.type !== "ArrowFunctionExpression" && fn.type !== "FunctionExpression" && fn.type !== "FunctionDeclaration") {
    fn = fn.parent;
  }
  if (!fn || !fn.async) return false;

  const targetStart = node.range?.[0] ?? 0;
  let found = false;
  function visit(n) {
    if (!n || found) return;
    if (n !== fn && (n.type === "ArrowFunctionExpression" || n.type === "FunctionExpression" || n.type === "FunctionDeclaration")) {
      return;
    }
    if (n.type === "AwaitExpression" && (n.range?.[1] ?? 0) <= targetStart) {
      found = true;
      return;
    }
    for (const key of Object.keys(n)) {
      if (key === "parent") continue;
      const val = n[key];
      if (Array.isArray(val)) val.forEach(visit);
      else if (val && typeof val.type === "string") visit(val);
    }
  }
  visit(fn.body);
  return found;
}

export const hermeshPlugin = {
  rules: {
    "no-silent-promise-catch": {
      meta: {
        type: "problem",
        docs: {
          description: "Disallow empty .catch(() => {}) handlers that silently swallow async failures without user feedback or reason comment.",
        },
        messages: {
          silentCatch:
            "Do not silently swallow promise rejections with an empty .catch(); surface localized feedback or document why inside the block.",
        },
        schema: [],
      },
      create(context) {
        const sourceCode = context.sourceCode;
        return {
          CallExpression(node) {
            if (
              node.callee.type === "MemberExpression" &&
              !node.callee.computed &&
              node.callee.property.type === "Identifier" &&
              node.callee.property.name === "catch" &&
              node.arguments.length >= 1
            ) {
              const handler = node.arguments[0];
              if (handler.type === "ArrowFunctionExpression" || handler.type === "FunctionExpression") {
                if (handler.body.type === "BlockStatement") {
                  const hasCode = handler.body.body.length > 0;
                  const hasComment = sourceCode.getCommentsInside(handler.body).length > 0;
                  if (!hasCode && !hasComment) {
                    context.report({ node: handler, messageId: "silentCatch" });
                  }
                } else if (
                  (handler.body.type === "Identifier" && handler.body.name === "undefined") ||
                  (handler.body.type === "Literal" && handler.body.value === null) ||
                  (handler.body.type === "UnaryExpression" && handler.body.operator === "void")
                ) {
                  context.report({ node: handler, messageId: "silentCatch" });
                }
              }
            }
          },
        };
      },
    },

    "no-sync-window-close": {
      meta: {
        type: "problem",
        docs: {
          description:
            "Require window.close() in renderer handlers to be deferred (setTimeout / after await) to avoid close-during-click races (36660b40).",
        },
        messages: {
          syncClose:
            "Defer window.close() via setTimeout(() => window.close(), 0) instead of calling it synchronously inside an input/event handler.",
        },
        schema: [],
      },
      create(context) {
        return {
          CallExpression(node) {
            if (
              node.callee.type === "MemberExpression" &&
              !node.callee.computed &&
              node.callee.object.type === "Identifier" &&
              node.callee.object.name === "window" &&
              node.callee.property.type === "Identifier" &&
              node.callee.property.name === "close" &&
              node.arguments.length === 0
            ) {
              let cur = node.parent;
              let deferred = false;
              while (cur) {
                if (
                  cur.type === "CallExpression" &&
                  cur.callee.type === "Identifier" &&
                  (cur.callee.name === "setTimeout" || cur.callee.name === "queueMicrotask" || cur.callee.name === "requestAnimationFrame")
                ) {
                  deferred = true;
                  break;
                }
                cur = cur.parent;
              }
              if (!deferred && !hasPrecedingAwaitInFunction(node)) {
                context.report({ node, messageId: "syncClose" });
              }
            }
          },
        };
      },
    },

    "require-effect-cleanup": {
      meta: {
        type: "problem",
        docs: {
          description: "Require useEffect/useLayoutEffect registering DOM listeners, intervals, or observers to return a cleanup function.",
        },
        messages: {
          missingCleanup:
            "{{kind}} inside {{hook}} has no cleanup return; remove listeners/intervals/observers on unmount to prevent ghost UI state.",
        },
        schema: [],
      },
      create(context) {
        function hasOnceOrSignal(callNode) {
          const opts = callNode.arguments[2];
          if (!opts || opts.type !== "ObjectExpression") return false;
          return opts.properties.some(
            (p) =>
              p.type === "Property" &&
              p.key.type === "Identifier" &&
              ((p.key.name === "once" && p.value.type === "Literal" && p.value.value === true) || p.key.name === "signal"),
          );
        }

        function bodyHasReturnWithValue(block) {
          let found = false;
          function visit(n) {
            if (!n || found) return;
            if (n.type === "ArrowFunctionExpression" || n.type === "FunctionExpression" || n.type === "FunctionDeclaration") return;
            if (n.type === "ReturnStatement" && n.argument) {
              found = true;
              return;
            }
            for (const key of Object.keys(n)) {
              if (key === "parent") continue;
              const val = n[key];
              if (Array.isArray(val)) val.forEach(visit);
              else if (val && typeof val.type === "string") visit(val);
            }
          }
          visit(block);
          return found;
        }

        return {
          CallExpression(node) {
            const hookName =
              node.callee.type === "Identifier" && (node.callee.name === "useEffect" || node.callee.name === "useLayoutEffect")
                ? node.callee.name
                : null;
            if (!hookName) return;
            const cb = node.arguments[0];
            if (!cb || (cb.type !== "ArrowFunctionExpression" && cb.type !== "FunctionExpression")) return;
            if (cb.body.type !== "BlockStatement") return;
            if (bodyHasReturnWithValue(cb.body)) return;

            function scanForLeaks(n) {
              if (!n) return;
              if (n.type === "ArrowFunctionExpression" || n.type === "FunctionExpression" || n.type === "FunctionDeclaration") return;
              if (n.type === "CallExpression") {
                if (
                  n.callee.type === "MemberExpression" &&
                  n.callee.property.type === "Identifier" &&
                  n.callee.property.name === "addEventListener" &&
                  !hasOnceOrSignal(n)
                ) {
                  context.report({ node: n, messageId: "missingCleanup", data: { kind: "addEventListener", hook: hookName } });
                } else if (n.callee.type === "Identifier" && n.callee.name === "setInterval") {
                  context.report({ node: n, messageId: "missingCleanup", data: { kind: "setInterval", hook: hookName } });
                }
              } else if (
                n.type === "NewExpression" &&
                n.callee.type === "Identifier" &&
                (n.callee.name === "ResizeObserver" || n.callee.name === "MutationObserver" || n.callee.name === "IntersectionObserver")
              ) {
                context.report({ node: n, messageId: "missingCleanup", data: { kind: n.callee.name, hook: hookName } });
              }
              for (const key of Object.keys(n)) {
                if (key === "parent") continue;
                const val = n[key];
                if (Array.isArray(val)) val.forEach(scanForLeaks);
                else if (val && typeof val.type === "string") scanForLeaks(val);
              }
            }
            scanForLeaks(cb.body);
          },
        };
      },
    },

    "no-unlocalized-jsx-attr": {
      meta: {
        type: "problem",
        docs: {
          description: "Disallow hardcoded English strings in user-visible JSX attributes (aria-label, title, placeholder) in renderer components.",
        },
        messages: {
          unlocalizedAttr: 'Attribute `{{name}}="{{value}}"` is hardcoded in English; route user-facing text through i18n t(...).',
        },
        schema: [],
      },
      create(context) {
        return {
          JSXAttribute(node) {
            if (node.name.type !== "JSXIdentifier") return;
            const attr = node.name.name;
            if (attr !== "aria-label" && attr !== "title" && attr !== "placeholder") return;
            if (!node.value || node.value.type !== "Literal" || typeof node.value.value !== "string") return;
            const val = node.value.value.trim();
            if (!/[A-Za-z]{3,}/.test(val)) return;
            if (TECH_PLACEHOLDER_RE.test(val)) return;
            context.report({ node, messageId: "unlocalizedAttr", data: { name: attr, value: val } });
          },
        };
      },
    },

    "no-hardcoded-theme-color": {
      meta: {
        type: "problem",
        docs: {
          description:
            "Disallow hardcoded #hex, rgb/rgba, hsl/hsla, or literal white/black colors in JSX inline style objects so dark and light themes stay consistent.",
        },
        messages: {
          hardcodedColor:
            'Inline style `{{prop}}: "{{value}}"` hardcodes a theme-blind color; use a semantic CSS variable (`var(--...)`) defined for both light and dark modes.',
        },
        schema: [],
      },
      create(context) {
        const COLOR_PROPS = new Set([
          "color",
          "background",
          "backgroundColor",
          "border",
          "borderColor",
          "borderTopColor",
          "borderRightColor",
          "borderBottomColor",
          "borderLeftColor",
          "outlineColor",
          "boxShadow",
          "fill",
          "stroke",
        ]);
        const RAW_COLOR_RE = /#[0-9a-fA-F]{3,8}\b|\brgba?\s*\(|\bhsla?\s*\(|^(?:white|black)$/i;

        return {
          JSXAttribute(node) {
            if (node.name.type !== "JSXIdentifier" || node.name.name !== "style") return;
            if (!node.value || node.value.type !== "JSXExpressionContainer") return;
            const expr = node.value.expression;
            if (!expr || expr.type !== "ObjectExpression") return;
            for (const prop of expr.properties) {
              if (prop.type !== "Property") continue;
              const keyName =
                prop.key.type === "Identifier" ? prop.key.name : prop.key.type === "Literal" ? String(prop.key.value) : "";
              if (!COLOR_PROPS.has(keyName)) continue;
              if (prop.value.type === "Literal" && typeof prop.value.value === "string") {
                const val = prop.value.value.trim();
                if (RAW_COLOR_RE.test(val)) {
                  context.report({ node: prop, messageId: "hardcodedColor", data: { prop: keyName, value: val } });
                }
              }
            }
          },
        };
      },
    },
  },
};
