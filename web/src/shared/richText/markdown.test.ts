// @vitest-environment happy-dom
import { describe, expect, it } from 'vitest';
import { hasFormatting, parseBlocks, plainText, previewText, toHtml } from './format';

const md = (text: string) => toHtml(parseBlocks(text, 'markdown'));

// The task description the owner reported shown as raw text, 28 Dec 2026.
const TASK = [
  '**Wave 1** · Plan: `.scratch/pramiti-rewrite/PLAN.md`, step 5 · Critical path',
  '',
  '**Needs:** nothing, ready to start.',
  '**Unlocks:** step 7.',
  '',
  '- Port `contracts.wire`, `closed_sets`, `write_link` to `pramiti.contracts`.',
  '- Add byte size as a signed Artifact field (Q-0090 B).',
  '',
  '**Done when:** the vectors test passes.',
].join('\n');

describe('Markdown', () => {
  it('reads the task description that showed raw', () => {
    expect(md(TASK)).toBe(
      '<p><strong>Wave 1</strong> · Plan: <code>.scratch/pramiti-rewrite/PLAN.md</code>, step 5 · Critical path</p>' +
        '<p><strong>Needs:</strong> nothing, ready to start.<br><strong>Unlocks:</strong> step 7.</p>' +
        '<ul><li>Port <code>contracts.wire</code>, <code>closed_sets</code>, <code>write_link</code> to <code>pramiti.contracts</code>.</li>' +
        '<li>Add byte size as a signed Artifact field (Q-0090 B).</li></ul>' +
        '<p><strong>Done when:</strong> the vectors test passes.</p>'
    );
  });

  it('reads *italic* and _italic_, **bold** and __bold__, and ***both***', () => {
    expect(md('*one* and _two_')).toBe('<p><em>one</em> and <em>two</em></p>');
    expect(md('**one** and __two__')).toBe('<p><strong>one</strong> and <strong>two</strong></p>');
    expect(md('***both*** and ___both___')).toBe('<p><strong><em>both</em></strong> and <strong><em>both</em></strong></p>');
    expect(md('**bold with *italic* inside**')).toBe('<p><strong>bold with <em>italic</em> inside</strong></p>');
    expect(md('*italic with **bold** inside*')).toBe('<p><em>italic with <strong>bold</strong> inside</em></p>');
  });

  it('reads ~~struck~~ text', () => {
    expect(md('~~gone~~ and kept')).toBe('<p><s>gone</s> and kept</p>');
  });

  it('shows a lone * or ** that is no mark as itself', () => {
    expect(md('5 * 3 = 15')).toBe('<p>5 * 3 = 15</p>');
    expect(md('2**10 is 1024')).toBe('<p>2**10 is 1024</p>');
    expect(md('**')).toBe('<p>**</p>');
    expect(md('*')).toBe('<p>*</p>');
    expect(md('a ** b')).toBe('<p>a ** b</p>');
    expect(md('**not closed')).toBe('<p>**not closed</p>');
    expect(md('*not closed either')).toBe('<p>*not closed either</p>');
    expect(md('rated 4* out of 5*')).toBe('<p>rated 4* out of 5*</p>');
    expect(md('snake_case_name')).toBe('<p>snake_case_name</p>');
    expect(md('\\*not italic\\*')).toBe('<p>*not italic*</p>');
  });

  it('reads -, * and + bullets alike', () => {
    const list = '<ul><li>a</li><li>b</li></ul>';
    expect(md('- a\n- b')).toBe(list);
    expect(md('* a\n* b')).toBe(list);
    expect(md('+ a\n+ b')).toBe(list);
  });

  it('reads numbered lists, keeping where they start, and past blank lines', () => {
    expect(md('1. one\n2. two')).toBe('<ol><li>one</li><li>two</li></ol>');
    expect(md('3. three\n4. four')).toBe('<ol start="3"><li>three</li><li>four</li></ol>');
    expect(md('1. one\n\n2. two')).toBe('<ol><li>one</li><li>two</li></ol>');
    expect(md('1) one\n2) two')).toBe('<ol><li>one</li><li>two</li></ol>');
  });

  it('reads nested lists, mixed kinds, and lines indented under an item', () => {
    expect(md('- a\n  - b\n    - c\n- d')).toBe('<ul><li>a<ul><li>b<ul><li>c</li></ul></li></ul></li><li>d</li></ul>');
    expect(md('1. first\n   - detail\n   - more\n2. second')).toBe(
      '<ol><li>first<ul><li>detail</li><li>more</li></ul></li><li>second</li></ol>'
    );
    expect(md('- item\n  goes on here\n- next')).toBe('<ul><li>item<br>goes on here</li><li>next</li></ul>');
  });

  it('reads task boxes', () => {
    expect(md('- [x] done\n- [ ] not yet')).toBe(
      '<ul><li><input type="checkbox" disabled checked> done</li><li><input type="checkbox" disabled> not yet</li></ul>'
    );
  });

  it('reads headings, and # without a space as text', () => {
    expect(md('# One\n## Two\n###### Six')).toBe('<h1>One</h1><h2>Two</h2><h6>Six</h6>');
    expect(md('## Closed ##')).toBe('<h2>Closed</h2>');
    expect(md('#hashtag and #1')).toBe('<p>#hashtag and #1</p>');
  });

  it('reads quotes, with Markdown inside', () => {
    expect(md('> *said* this\n> - and a list')).toBe('<blockquote><p><em>said</em> this</p><ul><li>and a list</li></ul></blockquote>');
  });

  it('reads fenced code, keeping marks in it as they are', () => {
    expect(md('```ts\nconst a = **b** * c;\n```')).toBe('<pre><code>const a = **b** * c;</code></pre>');
    expect(md('`**not bold**`')).toBe('<p><code>**not bold**</code></p>');
  });

  it('reads links, only to web addresses', () => {
    expect(md('[the plan](https://example.com/plan) and https://x.com')).toBe(
      '<p><a href="https://example.com/plan">the plan</a> and <a href="https://x.com">https://x.com</a></p>'
    );
    expect(md('[x](javascript:alert(1))')).toBe('<p>[x](javascript:alert(1))</p>');
  });

  it('reads rules written as ---, *** and ___', () => {
    expect(md('above\n\n---\n\nbelow')).toBe('<p>above</p><hr><p>below</p>');
    expect(md('***')).toBe('<hr>');
    expect(md('* * *')).toBe('<hr>');
    expect(md('___')).toBe('<hr>');
  });

  it('reads tables', () => {
    expect(md('| Step | Who |\n|---|:-:|\n| 5 | **me** |\n| 7 | you |')).toBe(
      '<table><thead><tr><th>Step</th><th style="text-align:center">Who</th></tr></thead>' +
        '<tbody><tr><td>5</td><td style="text-align:center"><strong>me</strong></td></tr><tr><td>7</td><td style="text-align:center">you</td></tr></tbody></table>'
    );
    expect(md('a | b, not a table')).toBe('<p>a | b, not a table</p>');
  });

  it('never reads HTML', () => {
    expect(md('<script>alert(1)</script> <b>x</b>')).toBe('<p>&lt;script&gt;alert(1)&lt;/script&gt; &lt;b&gt;x&lt;/b&gt;</p>');
  });

  it('keeps chat messages as chat apps write them', () => {
    expect(toHtml(parseBlocks('*bold* _italic_'))).toBe('<p><strong>bold</strong> <em>italic</em></p>');
    expect(toHtml(parseBlocks('# not a heading in chat'))).toBe('<p># not a heading in chat</p>');
  });
});

describe('Markdown as plain words', () => {
  it('drops the marks', () => {
    expect(plainText('# Title\n\n**bold** and *it*\n\n---\n\n- [x] done', 'markdown')).toBe('Title\nbold and it\n\n- done');
  });

  it('gives a one-line preview', () => {
    expect(previewText(TASK)).toBe(
      'Wave 1 · Plan: .scratch/pramiti-rewrite/PLAN.md, step 5 · Critical path Needs: nothing, ready to start. Unlocks: step 7. - Port contracts.wire, closed_sets, write_link to pramiti.contracts. - Add byte size as a signed Artifact field (Q-0090 B). Done when: the vectors test passes.'
    );
    expect(previewText('5 * 3 and **')).toBe('5 * 3 and **');
  });

  it('says whether there is any formatting to preview', () => {
    expect(hasFormatting('just words\nand more')).toBe(false);
    expect(hasFormatting('some **bold**')).toBe(true);
    expect(hasFormatting('- a list')).toBe(true);
  });
});
