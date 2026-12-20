import AsyncStorage from '@react-native-async-storage/async-storage';

const KEY = 'server-url';

/** null means: nothing saved, use the default. Storage problems are treated the same. */
export const loadUrl = () => AsyncStorage.getItem(KEY).catch(() => null);

export const saveUrl = (url: string | null) =>
  url === null ? AsyncStorage.removeItem(KEY) : AsyncStorage.setItem(KEY, url);
