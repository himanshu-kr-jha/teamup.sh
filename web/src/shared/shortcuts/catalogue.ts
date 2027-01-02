import { IS_MAC, comboAria, comboText, parseCombo, type Combo } from './keys';

/**
 * Every shortcut in the app, in one list: the cheat sheet is drawn from it,
 * tooltips read their keys from it, and a component binds a handler to an id
 * here rather than writing its keys out itself, so no two places can disagree
 * about what a key does.
 */
export type ShortcutId =
  | 'palette'
  | 'new'
  | 'help'
  | 'search'
  | 'close'
  | 'view.sidebar'
  | 'view.focus'
  | 'go.chat'
  | 'go.mail'
  | 'go.tasks'
  | 'go.drive'
  | 'go.calendar'
  | 'go.notes'
  | 'go.projects'
  | 'go.organization'
  | 'go.settings'
  | 'call.mic'
  | 'call.camera'
  | 'call.share'
  | 'call.chat'
  | 'call.hand'
  | 'call.talk'
  | 'task.new'
  | 'task.edit'
  | 'task.assign'
  | 'task.status'
  | 'task.priority'
  | 'task.due'
  | 'task.labels'
  | 'task.comment'
  | 'task.peek'
  | 'board.filter'
  | 'board.display'
  | 'board.next'
  | 'board.previous'
  | 'board.left'
  | 'board.right'
  | 'board.open'
  | 'board.move'
  | 'chat.previous'
  | 'chat.next'
  | 'chat.nextUnread'
  | 'chat.previousUnread'
  | 'mail.compose'
  | 'mail.next'
  | 'mail.previous'
  | 'mail.open'
  | 'mail.archive'
  | 'mail.trash'
  | 'mail.markRead'
  | 'mail.markUnread'
  | 'mail.search'
  | 'drive.open'
  | 'drive.rename'
  | 'drive.trash';

export type ShortcutSection = 'Anywhere' | 'Go to' | 'In a call' | 'Tasks' | 'Task board' | 'Chat' | 'Mail' | 'Drive';

export interface ShortcutInfo {
  id: ShortcutId;
  section: ShortcutSection;
  label: string;
  /** Alternatives; the first is the one tooltips show. */
  keys: string[];
}

export const SHORTCUTS: ShortcutInfo[] = [
  { id: 'new', section: 'Anywhere', label: 'New: a message, channel, task or meeting', keys: ['c'] },
  { id: 'palette', section: 'Anywhere', label: 'Search people, channels, tasks and pages', keys: ['mod+k'] },
  { id: 'help', section: 'Anywhere', label: 'Show keyboard shortcuts', keys: ['?', 'mod+/'] },
  { id: 'search', section: 'Anywhere', label: 'Search on this page', keys: ['/'] },
  { id: 'close', section: 'Anywhere', label: 'Close a dialog, menu or panel', keys: ['escape'] },
  { id: 'view.sidebar', section: 'Anywhere', label: 'Collapse or open the sidebar', keys: ['mod+\\'] },
  { id: 'view.focus', section: 'Anywhere', label: 'Focus view: hide the sidebar, or bring it back', keys: ['mod+.'] },

  { id: 'go.chat', section: 'Go to', label: 'Chat', keys: ['g c'] },
  { id: 'go.mail', section: 'Go to', label: 'Mail', keys: ['g e'] },
  { id: 'go.tasks', section: 'Go to', label: 'Tasks', keys: ['g t'] },
  { id: 'go.drive', section: 'Go to', label: 'Drive', keys: ['g d'] },
  { id: 'go.calendar', section: 'Go to', label: 'Calendar', keys: ['g k'] },
  { id: 'go.notes', section: 'Go to', label: 'Meeting notes', keys: ['g m'] },
  { id: 'go.projects', section: 'Go to', label: 'Projects', keys: ['g p'] },
  { id: 'go.organization', section: 'Go to', label: 'Organization', keys: ['g o'] },
  { id: 'go.settings', section: 'Go to', label: 'Settings', keys: ['g s'] },

  { id: 'call.mic', section: 'In a call', label: 'Turn your microphone on or off', keys: ['mod+d'] },
  { id: 'call.camera', section: 'In a call', label: 'Turn your camera on or off', keys: ['mod+e'] },
  { id: 'call.share', section: 'In a call', label: 'Share your screen, or stop', keys: ['mod+shift+s'] },
  { id: 'call.chat', section: 'In a call', label: 'Open or close the meeting chat', keys: ['mod+alt+c'] },
  { id: 'call.hand', section: 'In a call', label: 'Raise or lower your hand', keys: ['mod+shift+h'] },
  { id: 'call.talk', section: 'In a call', label: 'Hold to talk while muted', keys: ['space'] },

  { id: 'task.new', section: 'Tasks', label: 'New task, on the board', keys: ['c'] },
  { id: 'task.peek', section: 'Tasks', label: 'Quick look at the task a card is on', keys: ['space'] },
  { id: 'task.status', section: 'Tasks', label: 'Change the status', keys: ['s'] },
  { id: 'task.priority', section: 'Tasks', label: 'Change the priority', keys: ['p'] },
  { id: 'task.assign', section: 'Tasks', label: 'Change who it is assigned to', keys: ['a'] },
  { id: 'task.due', section: 'Tasks', label: 'Change the due date', keys: ['d'] },
  { id: 'task.labels', section: 'Tasks', label: 'Add a label', keys: ['l'] },
  { id: 'task.comment', section: 'Tasks', label: 'Write a comment', keys: ['c', 'm'] },
  { id: 'task.edit', section: 'Tasks', label: 'Edit the description', keys: ['e'] },

  { id: 'board.filter', section: 'Task board', label: 'Filter the board', keys: ['f'] },
  { id: 'board.display', section: 'Task board', label: 'Display options', keys: ['shift+v'] },
  { id: 'board.next', section: 'Task board', label: 'Next card', keys: ['j', 'arrowdown'] },
  { id: 'board.previous', section: 'Task board', label: 'Previous card', keys: ['k', 'arrowup'] },
  { id: 'board.left', section: 'Task board', label: 'Card in the column to the left', keys: ['arrowleft'] },
  { id: 'board.right', section: 'Task board', label: 'Card in the column to the right', keys: ['arrowright'] },
  { id: 'board.open', section: 'Task board', label: 'Open the card', keys: ['enter'] },
  { id: 'board.move', section: 'Task board', label: 'Move the card to another column', keys: ['m'] },

  { id: 'chat.previous', section: 'Chat', label: 'Previous conversation', keys: ['alt+arrowup'] },
  { id: 'chat.next', section: 'Chat', label: 'Next conversation', keys: ['alt+arrowdown'] },
  { id: 'chat.previousUnread', section: 'Chat', label: 'Previous unread conversation', keys: ['alt+shift+arrowup'] },
  { id: 'chat.nextUnread', section: 'Chat', label: 'Next unread conversation', keys: ['alt+shift+arrowdown'] },

  { id: 'mail.compose', section: 'Mail', label: 'Write a new message', keys: ['c'] },
  { id: 'mail.next', section: 'Mail', label: 'Next conversation', keys: ['j'] },
  { id: 'mail.previous', section: 'Mail', label: 'Previous conversation', keys: ['k'] },
  { id: 'mail.open', section: 'Mail', label: 'Open the conversation', keys: ['enter'] },
  { id: 'mail.archive', section: 'Mail', label: 'Archive', keys: ['e'] },
  { id: 'mail.trash', section: 'Mail', label: 'Move to trash', keys: ['#'] },
  { id: 'mail.markRead', section: 'Mail', label: 'Mark as read', keys: ['shift+i'] },
  { id: 'mail.markUnread', section: 'Mail', label: 'Mark as unread', keys: ['shift+u'] },
  { id: 'mail.search', section: 'Mail', label: 'Search mail', keys: ['/'] },

  { id: 'drive.open', section: 'Drive', label: 'Open the file or folder', keys: ['enter'] },
  { id: 'drive.rename', section: 'Drive', label: 'Rename', keys: ['f2'] },
  { id: 'drive.trash', section: 'Drive', label: 'Move to trash', keys: ['delete'] },
];

export const SECTIONS: { name: ShortcutSection; note?: string }[] = [
  { name: 'Anywhere' },
  { name: 'Go to', note: 'Press G, then the letter.' },
  { name: 'In a call', note: 'While a call is open, here or in its corner window.' },
  { name: 'Tasks', note: 'New task and quick look on the board; the rest on a task and in its quick look, where Esc closes it.' },
  { name: 'Task board', note: 'On the task board. Press M on a card, then the arrows to choose its column and Space to drop it.' },
  { name: 'Chat' },
  { name: 'Mail', note: 'On the Mail page; J and K step through the list, or between conversations once one is open.' },
  { name: 'Drive', note: 'On a file or folder in Drive.' },
];

const BY_ID = new Map(SHORTCUTS.map((s) => [s.id, s]));

export function shortcutInfo(id: ShortcutId): ShortcutInfo {
  return BY_ID.get(id)!;
}

export function shortcutCombos(id: ShortcutId): Combo[] {
  return shortcutInfo(id).keys.map(parseCombo);
}

/** "Ctrl+D", or "Cmd+D" on a Mac: the keys as a tooltip says them. */
export function shortcutText(id: ShortcutId, mac = IS_MAC): string {
  return comboText(parseCombo(shortcutInfo(id).keys[0]), mac);
}

/**
 * What a button with a shortcut carries: its tooltip with the keys added, and
 * aria-keyshortcuts so a screen reader can say them too.
 */
export function shortcutHint(id: ShortcutId, label: string, mac = IS_MAC) {
  const aria = shortcutInfo(id)
    .keys.map((k) => comboAria(parseCombo(k), mac))
    .filter((k): k is string => !!k);
  return {
    title: `${label} (${shortcutText(id, mac)})`,
    'aria-keyshortcuts': aria.length > 0 ? aria.join(' ') : undefined,
  };
}

/** "Ctrl" or "Cmd", for sentences about the modifier keys. */
export const MOD_NAME = IS_MAC ? 'Cmd' : 'Ctrl';
