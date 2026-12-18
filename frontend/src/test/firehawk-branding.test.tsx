import { afterEach, describe, expect, it } from 'vitest';
import { buildAntdThemeConfig } from '@/hooks/useTheme';
import { applyDocumentLanguage, getLanguageDirection } from '@/i18n/react';
import { getFirehawkVersionInfo } from '@/lib/panel-version';

describe('Firehawk VPN branding contracts', () => {
  afterEach(() => {
    delete window.FIREHAWK_PRODUCT_NAME;
    delete window.FIREHAWK_VER;
    delete window.FIREHAWK_CORE_VER;
    delete window.FIREHAWK_CORE_COMMIT;
    document.documentElement.lang = 'en';
    document.documentElement.dir = 'ltr';
  });

  it('exposes default Firehawk product and core foundation metadata', () => {
    expect(getFirehawkVersionInfo()).toEqual({
      productName: 'Firehawk VPN',
      productVersion: '2.0.0-dev',
      coreVersion: '3.12.0',
      coreCommit: '3aea3db9',
    });
  });

  it('reads runtime-injected Firehawk metadata from window', () => {
    window.FIREHAWK_PRODUCT_NAME = 'Firehawk VPN';
    window.FIREHAWK_VER = '2.0.0-rc1';
    window.FIREHAWK_CORE_VER = '3.12.0';
    window.FIREHAWK_CORE_COMMIT = '3aea3db9';
    expect(getFirehawkVersionInfo()).toEqual({
      productName: 'Firehawk VPN',
      productVersion: '2.0.0-rc1',
      coreVersion: '3.12.0',
      coreCommit: '3aea3db9',
    });
  });

  it('switches document direction dynamically for RTL and LTR languages', () => {
    expect(getLanguageDirection('fa-IR')).toBe('rtl');
    expect(applyDocumentLanguage('fa-IR')).toBe('rtl');
    expect(document.documentElement.lang).toBe('fa-IR');
    expect(document.documentElement.dir).toBe('rtl');

    expect(getLanguageDirection('ar-EG')).toBe('rtl');
    expect(applyDocumentLanguage('ar-EG')).toBe('rtl');
    expect(document.documentElement.dir).toBe('rtl');

    expect(getLanguageDirection('en-US')).toBe('ltr');
    expect(applyDocumentLanguage('en-US')).toBe('ltr');
    expect(document.documentElement.lang).toBe('en-US');
    expect(document.documentElement.dir).toBe('ltr');
  });

  it('applies Firehawk Charcoal & Flame palette with WCAG AA primary button contrast', () => {
    const dark = buildAntdThemeConfig(true, false);
    expect(dark.token?.colorBgBase).toBe('#12151c');
    expect(dark.token?.colorPrimary).toBe('#ff6b00');
    expect(dark.components?.Button?.primaryColor).toBe('#12151c');

    const ultra = buildAntdThemeConfig(true, true);
    expect(ultra.token?.colorBgBase).toBe('#000000');
    expect(ultra.token?.colorPrimary).toBe('#ff6b00');
    expect(ultra.components?.Button?.primaryColor).toBe('#12151c');

    const light = buildAntdThemeConfig(false, false);
    expect(light.token?.colorPrimary).toBe('#b84200');
    expect(light.components?.Button?.primaryColor).toBe('#ffffff');
  });
});
