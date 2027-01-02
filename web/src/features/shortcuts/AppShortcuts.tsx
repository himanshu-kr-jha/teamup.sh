import { useNavigate } from 'react-router-dom';
import { overlayOpen, useShortcut, useShortcutPanels } from '@/shared/shortcuts/ShortcutsProvider';
import { CheatSheet } from './CheatSheet';
import { CommandPalette } from './CommandPalette';
import { usePlaces } from './places';

/**
 * The shortcuts that work on every page: the palette, the cheat sheet and
 * going places. A page's own (C for a new task, Alt+arrows in chat) live with
 * that page.
 */
export function AppShortcuts() {
  const navigate = useNavigate();
  const places = usePlaces();
  const { help, palette, setHelp, setPalette } = useShortcutPanels();

  useShortcut('palette', () => setPalette(!palette), { inDialogs: true });
  // "?" closes the sheet it opened, but does not open it over somebody
  // else's dialog, where it may well be a question mark being typed.
  useShortcut(
    'help',
    () => {
      if (help) setHelp(false);
      else if (overlayOpen()) return false;
      else setHelp(true);
    },
    { inDialogs: true }
  );

  useShortcut('go.chat', () => void navigate('/chat'));
  useShortcut('go.mail', () => void navigate('/mail'), { enabled: places.mail });
  useShortcut('go.tasks', () => void navigate('/tasks'));
  useShortcut('go.drive', () => void navigate('/drive'));
  useShortcut('go.calendar', () => void navigate('/meetings'));
  useShortcut('go.notes', () => void navigate('/meetings/notes'), { enabled: places.notes });
  useShortcut('go.projects', () => void navigate('/projects'));
  useShortcut('go.organization', () => void navigate('/organization'), { enabled: places.organization });
  useShortcut('go.settings', () => void navigate('/settings'));

  return (
    <>
      <CheatSheet open={help} onOpenChange={setHelp} />
      <CommandPalette open={palette} onOpenChange={setPalette} />
    </>
  );
}
