import { describe, expect, it, vi } from 'vitest';
import { createManagementClient, ManagementApiError } from './api';
import { decodeAuth, readPanelKey, readParentKey } from './auth';

function encodeWithMask(prefix: 'enc::v1::' | 'enc::v2::', payload: object, maskStr: string): string {
  const bytes = new TextEncoder().encode(JSON.stringify(payload));
  const mask = new TextEncoder().encode(maskStr);
  let binary = '';
  for (let i = 0; i < bytes.length; i++) {
    binary += String.fromCharCode((bytes[i] ?? 0) ^ (mask[i % mask.length] ?? 0));
  }
  return prefix + btoa(binary);
}

describe('CPA auth extraction (decodeAuth / readPanelKey)', () => {
  const host = '146.56.102.98:18317';
  const userAgent = 'Mozilla/5.0 TestAgent';

  it('decodes plain JSON payload', () => {
    const raw = JSON.stringify({ state: { managementKey: 'plain-secret-key' } });
    expect(decodeAuth(raw, { host, userAgent })).toEqual({
      state: { managementKey: 'plain-secret-key' },
    });
  });

  it('decodes enc::v2:: using legacy host mask', () => {
    const raw = encodeWithMask(
      'enc::v2::',
      { state: { managementKey: 'v2-mask1-key' } },
      `cli-proxy-api-webui::secure-storage|${host}`,
    );
    expect(decodeAuth(raw, { host, userAgent })?.state?.managementKey).toBe('v2-mask1-key');
  });

  it('decodes enc::v2:: using v2 host mask', () => {
    const raw = encodeWithMask(
      'enc::v2::',
      { state: { managementKey: 'v2-mask2-key' } },
      `cli-proxy-api-webui::secure-storage|v2|${host}`,
    );
    expect(decodeAuth(raw, { host, userAgent })?.state?.managementKey).toBe('v2-mask2-key');
  });

  it('decodes enc::v1:: using host + userAgent mask', () => {
    const raw = encodeWithMask(
      'enc::v1::',
      { managementKey: 'v1-ua-key' },
      `cli-proxy-api-webui::secure-storage|${host}|${userAgent}`,
    );
    expect(decodeAuth(raw, { host, userAgent })?.managementKey).toBe('v1-ua-key');
  });

  it('returns null on corrupted base64 or wrong mask', () => {
    expect(decodeAuth('enc::v2::!!!not-base64!!!', { host, userAgent })).toBeNull();
    const wrongHost = encodeWithMask(
      'enc::v2::',
      { state: { managementKey: 'cpa-secret-management-key-exceeding-prefix-length-36' } },
      'cli-proxy-api-webui::secure-storage|other.host:9999',
    );
    expect(decodeAuth(wrongHost, { host, userAgent })).toBeNull();
  });

  it('reads and trims managementKey from Storage', () => {
    const encoded = encodeWithMask(
      'enc::v2::',
      { state: { managementKey: '  cpa-live-token  ' } },
      `cli-proxy-api-webui::secure-storage|v2|${host}`,
    );
    const mockStorage = {
      getItem: vi.fn((k: string) => (k === 'cli-proxy-auth' ? encoded : null)),
    };
    expect(readPanelKey(mockStorage, { host, userAgent })).toBe('cpa-live-token');
  });
});

describe('CPA parent React fiber fallback (readParentKey)', () => {
  it('extracts managementKey from __reactContainer hook getSnapshot', () => {
    const parentRoot = document.createElement('div');
    const fiber = {
      memoizedState: {
        memoizedState: {
          getSnapshot: () => ({ managementKey: '  fiber-snapshot-key  ' }),
        },
        next: null,
      },
      child: null,
      sibling: null,
    };
    (parentRoot as unknown as Record<string, unknown>).__reactContainer$abc123 = {
      current: { child: fiber },
    };

    const fakeParent = {
      document: {
        getElementById: (id: string) => (id === 'root' ? parentRoot : null),
      },
    };
    const fakeWin = { parent: fakeParent } as unknown as Window;

    expect(readParentKey(fakeWin)).toBe('fiber-snapshot-key');
  });

  it('extracts managementKey from __reactFiber queue.getSnapshot', () => {
    const parentRoot = document.createElement('div');
    const fiber = {
      memoizedState: {
        memoizedState: { other: true },
        queue: {
          getSnapshot: () => ({ managementKey: 'queue-snapshot-key' }),
        },
        next: null,
      },
    };
    (parentRoot as unknown as Record<string, unknown>).__reactFiber$xyz = {
      sibling: fiber,
    };

    const fakeParent = {
      document: {
        getElementById: (id: string) => (id === 'root' ? parentRoot : null),
      },
    };
    const fakeWin = { parent: fakeParent } as unknown as Window;

    expect(readParentKey(fakeWin)).toBe('queue-snapshot-key');
  });

  it('returns empty string safely on cross-origin SecurityError', () => {
    const fakeParent = {
      get document() {
        throw new DOMException('Blocked cross-origin frame', 'SecurityError');
      },
    };
    const fakeWin = { parent: fakeParent } as unknown as Window;
    expect(readParentKey(fakeWin)).toBe('');
  });
});

describe('ManagementClient error handling', () => {
  it('throws ManagementApiError with isAuthMissing when key is absent', async () => {
    const client = createManagementClient({
      getKey: () => '',
      fetchImpl: vi.fn(),
    });

    await expect(client.getState()).rejects.toMatchObject({
      name: 'ManagementApiError',
      status: 401,
      isAuthMissing: true,
    });
  });

  it('sends Bearer authorization and surfaces server JSON errors', async () => {
    const mockFetch = vi.fn(async () =>
      new Response(JSON.stringify({ error: 'base URL must be an http or https URL' }), {
        status: 400,
        headers: { 'content-type': 'application/json' },
      }),
    );

    const client = createManagementClient({
      getKey: () => 'test-token-123',
      fetchImpl: mockFetch,
    });

    await expect(client.putSettings({ base_url: 'ftp://invalid' })).rejects.toThrow(
      ManagementApiError,
    );
    await expect(client.putSettings({ base_url: 'ftp://invalid' })).rejects.toMatchObject({
      status: 400,
      message: '400 base URL must be an http or https URL',
      isAuthMissing: false,
    });

    expect(mockFetch).toHaveBeenCalledWith(
      '/v0/management/mistral/api',
      expect.objectContaining({
        method: 'POST',
        headers: expect.objectContaining({
          authorization: 'Bearer test-token-123',
        }),
      }),
    );
  });
});
