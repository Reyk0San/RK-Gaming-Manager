import { describe, expect, it } from 'vitest';
import { sanitizePersonalNotes } from './sanitize-personal-notes';

function renderNote(value?: string | null) {
  const root = document.createElement('div');
  root.innerHTML = sanitizePersonalNotes(value);
  return root;
}

describe('Personal Notes policy', () => {
  it.each([undefined, null, ''])('renders %s as empty', (value) => {
    expect(renderNote(value).childNodes).toHaveLength(0);
  });

  it('preserves StarterKit content and Unicode across repeated renders', () => {
    const html =
      '<h1>Été 🎮</h1><h2>二</h2><h3>III</h3><p><strong>b</strong><br><em>i</em><u>u</u><s>s</s><b>B</b><i>I</i><strike>S</strike><del>D</del></p><blockquote><p>quote</p></blockquote><hr><pre><code class="language-ts">code</code></pre><ul><li>x</li></ul><ol start="4" type="a"><li>y</li></ol>';
    const root = renderNote(html);
    expect(root.innerHTML).toBe(html);
    expect(root.querySelector('ol')?.start).toBe(4);
    expect(renderNote(root.innerHTML).isEqualNode(root)).toBe(true);
  });

  it('rejects active content, foreign namespaces, forms and embedded resources', () => {
    const root = renderNote(
      '<script type="text/plain">fixture</script><style></style><iframe></iframe><object></object><embed><form><input></form><svg><title>fixture</title></svg><math><mi>x</mi></math><img src="/fixture"><p>kept</p>',
    );
    expect([...root.querySelectorAll('*')].map((e) => e.localName)).toEqual(['p']);
    expect(root.textContent).toBe('kept');
  });

  it('prevents clobbering and scopes attributes to their elements', () => {
    const root = renderNote(
      '<p id="fixture" name="test" style="color:red" onclick="" data-x="x" aria-label="test" class="language-ts" href="/x">safe</p><ol start="bad" type="x"><li><code class="language-ts extra">code</code></li></ol>',
    );
    for (const element of root.querySelectorAll('*')) expect(element.attributes).toHaveLength(0);
  });

  it('keeps encoded text inert and repairs malformed nesting', () => {
    const root = renderNote('<p><b>&lt;img src="/fixture"&gt;</p><i>text');
    expect(root.querySelector('img')).toBeNull();
    expect(root.querySelector('b')?.textContent).toContain('<img');
    expect(root.querySelector('i')?.textContent).toBe('text');
  });

  it.each([
    'https://example.org',
    'http://example.org',
    '/games/1',
    '../games',
    'notes',
    '#here',
    'mailto:test@example.org',
    'tel:+33123456789',
  ])('controls link attributes for %s', (href) => {
    const a = renderNote(
      '<a href="' + href + '" target="fixture" rel="opener">text</a>',
    ).querySelector('a');
    expect(a?.getAttribute('href')).toBe(href);
    expect(a?.target).toBe('_blank');
    expect(a?.rel).toBe('noopener noreferrer nofollow');
  });

  it.each([
    '//example.org',
    'https://user@example.org',
    'javascript:',
    'data:,fixture',
    'file:///fixture',
    'ftp://example.org',
    'sms:123',
    'mailto:a@example.org?x=y',
    'tel:abc',
    'blob:fixture',
    'java&#9;script:',
  ])('rejects %s without losing text', (href) => {
    const root = renderNote('<a href="' + href + '" target="_blank">kept</a>');
    expect(root.textContent).toBe('kept');
    expect(root.querySelector('[href],[target],[rel]')).toBeNull();
  });
});
