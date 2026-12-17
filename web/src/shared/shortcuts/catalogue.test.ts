import { describe, expect, it } from 'vitest';
import { SECTIONS, SHORTCUTS, shortcutInfo } from './catalogue';
import { parseCombo } from './keys';

// Drive stage 2: Drive has a "go to" key, and its own keys (Enter opens, F2
// renames, Delete moves to trash) are listed in the shortcuts sheet (spec
// section 2, "Nav" and "Keyboard"). Written before the build; the ids, keys and
// labels are in .scratch/drive/stage-2-test-contract.md.

describe('Drive in the shortcuts', () => {
  it('goes to Drive with G then D, a key no other place uses', () => {
    const go = shortcutInfo('go.drive');
    expect(go).toMatchObject({ section: 'Go to', label: 'Drive', keys: ['g d'] });
    const goKeys = SHORTCUTS.filter((s) => s.section === 'Go to').map((s) => s.keys[0]);
    expect(new Set(goKeys).size).toBe(goKeys.length);
  });

  it('lists Go to Drive right after Tasks', () => {
    const ids = SHORTCUTS.filter((s) => s.section === 'Go to').map((s) => s.id);
    expect(ids.indexOf('go.drive')).toBe(ids.indexOf('go.tasks') + 1);
  });

  it('has a Drive section with Enter, F2 and Delete', () => {
    expect(SECTIONS.map((s) => s.name)).toContain('Drive');
    const drive = SHORTCUTS.filter((s) => s.section === 'Drive');
    expect(drive.map((s) => [s.id, s.label, s.keys])).toEqual([
      ['drive.open', 'Open the file or folder', ['enter']],
      ['drive.rename', 'Rename', ['f2']],
      ['drive.trash', 'Move to trash', ['delete']],
    ]);
    for (const s of drive) expect(parseCombo(s.keys[0])).toEqual({ kind: 'single', key: s.keys[0] });
  });
});
