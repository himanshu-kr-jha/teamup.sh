/**
 * Rules that keep every screen on the pieces and colours of @teamup/ui.
 *
 * Code written before them is listed in eslint-suppressions.json, which can
 * only shrink: a new hand-made button or a new fixed colour fails the check,
 * and a screen brought onto the library drops its lines with
 * `pnpm lint --prune-suppressions`.
 */

const PALETTE =
  'slate|gray|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose';
const UTILITY =
  'bg|text|border|border-[trblxy]|ring|ring-offset|fill|stroke|from|via|to|outline|decoration|divide|placeholder|caret|accent|shadow';

/** What a string may not hold, and what to use instead. */
const COLOUR_CHECKS = [
  {
    pattern: new RegExp(`(?:^|[\\s:'"\`!])(?:${UTILITY})-(?:${PALETTE})-\\d{2,3}(?:/\\d+)?(?![\\w-])`, 'g'),
    message:
      "'{{found}}' is a fixed colour that ignores dark mode and the organization's colour. Use a token: primary, muted-foreground, destructive, success, warning, info (and their -subtle forms).",
  },
  {
    pattern: /-\[(?:#[0-9a-fA-F]{3,8}|(?:rgb|hsl)a?\([^\]]*\))\]/g,
    message: "'{{found}}' is a hand-picked colour. Use a token from @teamup/ui (tokens.css).",
  },
  {
    pattern: /^#[0-9a-fA-F]{3,8}$/g,
    message: "'{{found}}' is a hand-picked colour. Use a token from @teamup/ui (tokens.css), as hsl(var(--primary)) if it must be a value.",
  },
  {
    pattern: /(?:^|[\s:'"`])text-\[\d+(?:\.\d+)?(?:px|rem|em)\]/g,
    message: "'{{found}}' is a text size off the list. Use text-caption, text-small, text-body, text-large, text-section, text-page or text-title (text-tiny only for a count or initials in a small circle).",
  },
];

const noRawColour = {
  meta: {
    type: 'suggestion',
    docs: { description: 'Colours and text sizes come from @teamup/ui, not from Tailwind\'s palette or hand-picked values.' },
    schema: [],
    messages: { raw: '{{message}}' },
  },
  create(context) {
    const check = (node, text) => {
      if (typeof text !== 'string' || text.length === 0) return;
      for (const { pattern, message } of COLOUR_CHECKS) {
        pattern.lastIndex = 0;
        for (const match of text.matchAll(pattern)) {
          const found = match[0].replace(/^[\s:'"`!]/, '');
          context.report({ node, messageId: 'raw', data: { message: message.replace('{{found}}', found) } });
        }
      }
    };
    return {
      Literal(node) {
        check(node, node.value);
      },
      TemplateElement(node) {
        check(node, node.value.cooked);
      },
    };
  },
};

const noRawButton = {
  meta: {
    type: 'suggestion',
    docs: { description: 'Buttons come from @teamup/ui, so every one has the same focus, pressed, disabled and busy looks.' },
    schema: [],
    messages: {
      raw: 'Use Button or IconButton from @teamup/ui instead of <button>: they bring the focus ring, the pressed and busy looks, a label for icons and a 44 px tap area on phones.',
    },
  },
  create(context) {
    return {
      JSXOpeningElement(node) {
        if (node.name.type === 'JSXIdentifier' && node.name.name === 'button') context.report({ node, messageId: 'raw' });
      },
    };
  },
};

export default { rules: { 'no-raw-colour': noRawColour, 'no-raw-button': noRawButton } };
