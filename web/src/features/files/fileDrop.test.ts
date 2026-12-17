// @vitest-environment happy-dom
import { afterEach, describe, expect, it } from 'vitest';
import { accepts, carriesFiles, checkDropped, guardFileDrops } from './fileDrop';

const file = (name: string, type: string, size = 10) => new File([new Uint8Array(size)], name, { type });
const png = file('roof.png', 'image/png');
const notes = file('notes.txt', 'text/plain');

describe('accepts', () => {
  it('takes anything when the place names no kinds', () => {
    expect(accepts(notes)).toBe(true);
    expect(accepts(notes, '')).toBe(true);
  });

  it('reads an accept list as a file picker does', () => {
    expect(accepts(png, 'image/*')).toBe(true);
    expect(accepts(notes, 'image/*')).toBe(false);
    expect(accepts(png, 'image/png, image/jpeg')).toBe(true);
    expect(accepts(file('a.gif', 'image/gif'), 'image/png,image/jpeg')).toBe(false);
  });

  it('knows a CSV by its name when the system gives it no type, or another one', () => {
    expect(accepts(file('people.csv', ''), '.csv,text/csv')).toBe(true);
    expect(accepts(file('PEOPLE.CSV', 'application/vnd.ms-excel'), '.csv,text/csv')).toBe(true);
    expect(accepts(file('people.xlsx', 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet'), '.csv,text/csv')).toBe(false);
  });
});

describe('carriesFiles', () => {
  it('is true only for files dragged in, not words or a link', () => {
    expect(carriesFiles({ types: ['Files'] } as unknown as DataTransfer)).toBe(true);
    expect(carriesFiles({ types: ['text/plain', 'text/uri-list'] } as unknown as DataTransfer)).toBe(false);
    expect(carriesFiles(null)).toBe(false);
  });
});

describe('checkDropped', () => {
  it('keeps every file a place for many takes', () => {
    const { files, message } = checkDropped([png, notes]);
    expect(files).toEqual([png, notes]);
    expect(message).toBeNull();
  });

  it('names a file of the wrong kind, with what the place takes', () => {
    const { files, message } = checkDropped([notes], { accept: 'image/*', multiple: false, what: 'a picture, such as a photo' });
    expect(files).toEqual([]);
    expect(message).toEqual({ tone: 'error', text: '"notes.txt" cannot be used here: drop a picture, such as a photo.' });
  });

  it('names a file too large, with its size and the most', () => {
    const big = file('huge.png', 'image/png', 3 * 1024 * 1024);
    const { files, message } = checkDropped([big], { accept: 'image/*', maxBytes: 2 * 1024 * 1024 });
    expect(files).toEqual([]);
    expect(message).toEqual({ tone: 'error', text: '"huge.png" is 3 MB, and the most this takes is 2 MB.' });
  });

  it('uses the first file where only one goes, and says so', () => {
    const second = file('second.png', 'image/png');
    const third = file('third.png', 'image/png');
    const { files, message } = checkDropped([png, second, third], { accept: 'image/*', multiple: false });
    expect(files).toEqual([png]);
    expect(message).toEqual({ tone: 'info', text: '"roof.png" was used. Only one file goes here, so the other 2 were left out.' });
  });

  it('says both when the only file it tries is the wrong kind', () => {
    const { files, message } = checkDropped([notes, png], { accept: 'image/*', multiple: false, what: 'a picture' });
    expect(files).toEqual([]);
    expect(message?.tone).toBe('error');
    expect(message?.text).toBe('"notes.txt" cannot be used here: drop a picture. Only one file goes here, so the other one was left out.');
  });

  it('keeps the good ones of several and names the rest', () => {
    const { files, message } = checkDropped([png, notes], { accept: 'image/png' });
    expect(files).toEqual([png]);
    expect(message?.tone).toBe('error');
    expect(message?.text).toContain('"notes.txt" cannot be used here');
  });

  it('has nothing to say about nothing', () => {
    expect(checkDropped([])).toEqual({ files: [], message: null });
  });
});

describe('guardFileDrops', () => {
  let undo: (() => void) | null = null;
  afterEach(() => {
    undo?.();
    undo = null;
    document.body.innerHTML = '';
  });

  const drag = (type: string, types: string[], target: EventTarget = document.body) => {
    const data = { types, dropEffect: 'copy' };
    const event = new Event(type, { bubbles: true, cancelable: true });
    Object.defineProperty(event, 'dataTransfer', { value: data });
    target.dispatchEvent(event);
    return { event, data };
  };

  it('keeps a file let go outside every drop zone from being opened by the browser', () => {
    undo = guardFileDrops(window);
    const over = drag('dragover', ['Files']);
    expect(over.event.defaultPrevented).toBe(true);
    expect(over.data.dropEffect).toBe('none');
    expect(drag('drop', ['Files']).event.defaultPrevented).toBe(true);
  });

  it('leaves words and links being dragged alone', () => {
    undo = guardFileDrops(window);
    expect(drag('dragover', ['text/plain']).event.defaultPrevented).toBe(false);
    expect(drag('drop', ['text/plain']).event.defaultPrevented).toBe(false);
  });

  it('leaves a drop zone that has taken the drag to say so itself', () => {
    undo = guardFileDrops(window);
    const zone = document.createElement('div');
    document.body.appendChild(zone);
    zone.addEventListener('dragover', (e) => {
      e.preventDefault();
      (e as unknown as { dataTransfer: { dropEffect: string } }).dataTransfer.dropEffect = 'copy';
    });
    expect(drag('dragover', ['Files'], zone).data.dropEffect).toBe('copy');
  });

  it('is gone once undone', () => {
    guardFileDrops(window)();
    expect(drag('dragover', ['Files']).event.defaultPrevented).toBe(false);
  });
});
