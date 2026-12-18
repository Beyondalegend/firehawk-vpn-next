import { useEffect, useState } from 'react';
import type { ReactNode } from 'react';
import { QuestionCircleOutlined } from '@ant-design/icons';
import { ConfigProvider } from 'antd';
import type { ConfigProviderProps } from 'antd/es/config-provider';
import type { Locale } from 'antd/es/locale';
import i18next from 'i18next';

const RTL_LANGUAGES = new Set(['fa-IR', 'ar-EG']);

function resolveDirection(language: string | undefined): 'rtl' | 'ltr' {
  return language && RTL_LANGUAGES.has(language) ? 'rtl' : 'ltr';
}

const antdLocaleLoaders: Record<string, () => Promise<{ default: Locale }>> = {
  'ar-EG': () => import('antd/es/locale/ar_EG'),
  'es-ES': () => import('antd/es/locale/es_ES'),
  'fa-IR': () => import('antd/es/locale/fa_IR'),
  'id-ID': () => import('antd/es/locale/id_ID'),
  'ja-JP': () => import('antd/es/locale/ja_JP'),
  'pt-BR': () => import('antd/es/locale/pt_BR'),
  'ru-RU': () => import('antd/es/locale/ru_RU'),
  'sk-SK': () => import('antd/es/locale/sk_SK'),
  'tr-TR': () => import('antd/es/locale/tr_TR'),
  'uk-UA': () => import('antd/es/locale/uk_UA'),
  'vi-VN': () => import('antd/es/locale/vi_VN'),
  'zh-CN': () => import('antd/es/locale/zh_CN'),
  'zh-TW': () => import('antd/es/locale/zh_TW'),
};

// Undefined keeps antd's built-in en_US.
let antdLocale: Locale | undefined;

export async function loadAntdLocale(language: string): Promise<void> {
  antdLocale = (await antdLocaleLoaders[language]?.())?.default;
}

// A Form.Item tooltip icon sits inside its <label>, so its "question-circle" name
// became part of every hinted field's name. FormField exposes the hint as a description.
const FORM_CONFIG: ConfigProviderProps['form'] = {
  tooltip: { icon: <QuestionCircleOutlined aria-hidden /> },
};

export function AntdRootConfig({ children }: { children: ReactNode }) {
  const [language, setLanguage] = useState<string>(() => i18next.language || 'en-US');
  const [locale, setLocale] = useState<Locale | undefined>(() => antdLocale);

  useEffect(() => {
    const handleChange = (lng: string) => {
      setLanguage(lng);
      void loadAntdLocale(lng).then(() => {
        setLocale(antdLocale);
      });
    };
    i18next.on('languageChanged', handleChange);
    return () => {
      i18next.off('languageChanged', handleChange);
    };
  }, []);

  const direction = resolveDirection(language);

  return (
    <ConfigProvider locale={locale} direction={direction} form={FORM_CONFIG}>
      {children}
    </ConfigProvider>
  );
}
