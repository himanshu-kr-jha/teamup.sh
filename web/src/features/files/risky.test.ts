import { describe, expect, it } from 'vitest';
import { RISKY_EXTENSIONS, isRisky, riskyKind, riskyWarning } from './risky';

describe('the risky list', () => {
  it('holds every program, script, installer and macro document the owner named', () => {
    const named = [
      'exe', 'msi', 'bat', 'cmd', 'com', 'ps1', 'psm1', 'vbs', 'vbe', 'js', 'jse', 'wsf', 'wsh', 'scr', 'pif',
      'cpl', 'hta', 'jar', 'apk', 'dll', 'sys', 'sh', 'bash', 'command', 'app', 'dmg', 'pkg', 'deb', 'rpm',
      'appimage', 'iso', 'lnk', 'reg', 'msc', 'xlsm', 'docm', 'pptm',
    ];
    for (const ext of named) expect(RISKY_EXTENSIONS[ext], ext).toBeDefined();
  });

  it('knows a risky file whatever the case of its name', () => {
    expect(isRisky('setup.exe')).toBe(true);
    expect(isRisky('SETUP.EXE')).toBe(true);
    expect(isRisky('Installer.AppImage')).toBe(true);
    expect(isRisky('deploy.sh')).toBe(true);
    expect(isRisky('Budget 2027.xlsm')).toBe(true);
  });

  it('goes by the last extension, so a program dressed as a document is still a program', () => {
    expect(isRisky('invoice.pdf.exe')).toBe(true);
    expect(isRisky('setup.exe.pdf')).toBe(false);
  });

  it('sees through the trailing dots and spaces Windows drops when it saves', () => {
    expect(isRisky('setup.exe.')).toBe(true);
    expect(isRisky('setup.exe  ')).toBe(true);
  });

  it('leaves ordinary files alone', () => {
    for (const name of ['photo.png', 'plan.pdf', 'notes.txt', 'budget.xlsx', 'letter.docx', 'deck.pptx', 'archive.zip', 'README', 'exe', '.bashrc']) {
      expect(isRisky(name), name).toBe(false);
    }
  });

  it('does not take an inherited property for an extension', () => {
    expect(riskyKind('x.constructor')).toBeNull();
    expect(riskyKind('x.toString')).toBeNull();
  });
});

describe('riskyWarning', () => {
  it('says what the file is, why that matters and whom to trust', () => {
    expect(riskyWarning('setup.exe', 'Ann')).toBe(
      'setup.exe is a program. Programs can harm your computer. Only open it if you trust Ann and expected this file.'
    );
    expect(riskyWarning('deploy.sh', 'Bob Baker')).toBe(
      'deploy.sh is a script. Scripts can harm your computer. Only open it if you trust Bob Baker and expected this file.'
    );
    expect(riskyWarning('Budget.xlsm', 'Cy')).toBe(
      'Budget.xlsm is a document with macros. Documents with macros can harm your computer. Only open it if you trust Cy and expected this file.'
    );
  });

  it('does not tell somebody to trust themselves with a file of their own', () => {
    expect(riskyWarning('setup.exe', false)).toBe(
      'setup.exe is a program. Programs can harm your computer. Only open it if you know where it came from.'
    );
    expect(riskyWarning('notes.txt', false)).toBeNull();
  });

  it('speaks of whoever sent it when nobody is named', () => {
    expect(riskyWarning('tool.msi')).toBe(
      'tool.msi is an installer. Installers can harm your computer. Only open it if you trust whoever sent it and expected this file.'
    );
    expect(riskyWarning('disk.iso', '  ')).toContain('trust whoever sent it');
  });

  it('is null for a file that is not risky', () => {
    expect(riskyWarning('photo.png', 'Ann')).toBeNull();
  });
});
