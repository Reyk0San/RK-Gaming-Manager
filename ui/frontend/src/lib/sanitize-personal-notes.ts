import createDOMPurify from 'dompurify';

// Shared by the HTML renderer and Tiptap's link parser / auto-linker.
export function isNoteLink(href: string): boolean {
  if (!href || /[\s\p{Cc}\\]/u.test(href) || href.startsWith('//')) return false;
  let url: URL;
  try {
    url = new URL(href, 'https://notes.invalid/');
  } catch {
    return false;
  }
  if (url.username || url.password) return false;
  switch (url.protocol) {
    case 'http:':
    case 'https:':
      return !/^[a-z][\w+.-]*:/i.test(href) || /^https?:\/\/[^/]/i.test(href);
    case 'mailto:':
      return /^mailto:[^@?#%]+@[^@?#%]+$/i.test(href);
    case 'tel:':
      return /^tel:\+?[0-9][0-9().-]*$/i.test(href);
    default:
      return false;
  }
}

// Private instance: these hooks must never change another component's policy.
const purifier = typeof window === 'undefined' ? null : createDOMPurify(window);
if (purifier?.isSupported) {
  purifier.addHook('uponSanitizeAttribute', (node, attr) => {
    const { attrName, attrValue } = attr;
    switch (node.nodeName) {
      case 'A':
        attr.keepAttr = attrName === 'href' && isNoteLink(attrValue);
        break;
      case 'OL':
        attr.keepAttr =
          (attrName === 'start' && /^-?\d{1,9}$/.test(attrValue)) ||
          (attrName === 'type' && /^[1aAiI]$/.test(attrValue));
        break;
      case 'CODE':
        attr.keepAttr = attrName === 'class' && /^language-[\w+#.-]{1,40}$/.test(attrValue);
        break;
      default:
        attr.keepAttr = false;
    }
  });
  purifier.addHook('afterSanitizeAttributes', (node) => {
    if (node.nodeName === 'A' && node.hasAttribute('href')) {
      node.setAttribute('target', '_blank');
      node.setAttribute('rel', 'noopener noreferrer nofollow');
    }
  });
}

export function sanitizePersonalNotes(value?: string | null): string {
  if (!value || !purifier?.isSupported) return '';
  return purifier.sanitize(value, {
    ALLOWED_TAGS: [
      'p',
      'br',
      'strong',
      'b',
      'em',
      'i',
      'u',
      's',
      'strike',
      'del',
      'h1',
      'h2',
      'h3',
      'ul',
      'ol',
      'li',
      'blockquote',
      'pre',
      'code',
      'hr',
      'a',
    ],
    ALLOWED_ATTR: ['href', 'start', 'type', 'class'],
    ALLOW_DATA_ATTR: false,
    ALLOW_ARIA_ATTR: false,
  });
}
