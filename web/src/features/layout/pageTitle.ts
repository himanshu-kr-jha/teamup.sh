/**
 * What the browser tab says on each page, such as "Chat - #release - TeamUp".
 * Every page used to be "TeamUp", so a row of tabs, the history and a
 * bookmark could not tell one from another.
 */

/** Most specific first: the first pattern that matches names the page. */
const PAGES: [RegExp, string][] = [
  [/^\/activity$/, 'Activity'],
  [/^\/chat(\/|$)/, 'Chat'],
  [/^\/mail(\/|$)/, 'Mail'],
  [/^\/meetings$/, 'Calendar'],
  [/^\/meetings\/standups$/, 'Stand-ups'],
  [/^\/meetings\/calls$/, 'Past calls'],
  [/^\/meetings\/notes$/, 'Meeting notes'],
  [/^\/calls\/standing\/[^/]+\/attendance$/, 'Attendance'],
  [/^\/calls\/standing\/[^/]+\/join$/, 'Stand-up'],
  [/^\/calls\/[^/]+\/minutes$/, 'Meeting notes'],
  [/^\/calls\/[^/]+$/, 'Call'],
  [/^\/field-work$/, 'Field work'],
  [/^\/tasks$/, 'Tasks'],
  [/^\/tasks\/reports$/, 'Task reports'],
  [/^\/tasks\/[^/]+$/, 'Task'],
  [/^\/projects$/, 'Projects'],
  [/^\/drive(\/|$)/, 'Drive'],
  [/^\/leave$/, 'Leave'],
  [/^\/leave\/requests$/, 'Leave requests'],
  [/^\/settings$/, 'Settings'],
  [/^\/organization$/, 'Organization'],
  [/^\/whats-new$/, 'What’s new'],
  [/^\/search$/, 'Search'],
  [/^\/share$/, 'Share'],
];

export function pageTitle(pathname: string, { conversation, brand }: { conversation?: string; brand?: string } = {}): string {
  const path = pathname.length > 1 ? pathname.replace(/\/+$/, '') : pathname;
  const page = PAGES.find(([pattern]) => pattern.test(path))?.[1] ?? 'Page not found';
  const name = brand?.trim() || 'TeamUp';
  const parts = [page];
  if (page === 'Chat' && path !== '/chat' && conversation) parts.push(conversation);
  parts.push(name);
  return parts.join(' - ');
}
