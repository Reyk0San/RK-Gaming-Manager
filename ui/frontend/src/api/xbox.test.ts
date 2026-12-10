import { expect, it, vi } from 'vitest';
import { isXboxVerificationUri, xboxApi, xboxAvatarUrl } from './xbox';

it('matches only the exact Device Flow destinations returned by the Go backend', () => {
  for (const host of ['microsoft.com', 'www.microsoft.com']) {
    for (const path of ['link', 'devicelogin']) {
      expect(isXboxVerificationUri(`https://${host}/${path}`)).toBe(true);
    }
  }
  for (const uri of [
    'http://www.microsoft.com/link',
    'https://www.microsoft.com:443/link',
    'https://www.microsoft.com/link?next=1',
    'https://www.microsoft.com/link#',
    'https://www.microsoft.com.attacker.test/link',
    'https://person@www.microsoft.com/link',
    'https://www.microsoft.com/redirect/../link',
    '//www.microsoft.com/link',
    'invalid',
  ]) {
    expect(isXboxVerificationUri(uri)).toBe(false);
  }
});

it('accepts a public Xbox avatar without allowing credentials or extra URL data', () => {
  expect(xboxAvatarUrl('https://images-eds-ssl.xboxlive.com/avatar.png')).toBe(
    'https://images-eds-ssl.xboxlive.com/avatar.png',
  );
  for (const uri of [
    undefined,
    'invalid',
    'http://images.xboxlive.com/a',
    'https://images.xboxlive.com.evil.test/a',
    'https://images.xboxlive.com/a?token=redacted',
    'https://someone@images.xboxlive.com/a',
    'https://images.xboxlive.com:444/a',
    'https://images.xboxlive.com/a#other',
  ]) {
    expect(xboxAvatarUrl(uri)).toBeUndefined();
  }
});

it('uses the existing authenticated JSON client with same-origin and no-store requests', async () => {
  const fetcher = vi
    .spyOn(globalThis, 'fetch')
    .mockResolvedValue(new Response(null, { status: 204 }));
  const signal = new AbortController().signal;
  try {
    await xboxApi.cancel('fixture/one', signal);
    expect(fetcher).toHaveBeenCalledWith('/api/sync/xbox/authorization/fixture%2Fone', {
      method: 'DELETE',
      mode: 'same-origin',
      cache: 'no-store',
      redirect: 'error',
      signal,
      credentials: 'include',
      headers: { 'Content-Type': 'application/json' },
    });
  } finally {
    fetcher.mockRestore();
  }
});
