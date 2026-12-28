import { useEffect, useState } from 'react';
import { getLocale, subscribeLocale } from './index';

/** Cho component tự vẽ lại khi ngôn ngữ đổi giữa chừng. */
export function useLocale() {
  const [state, setState] = useState(getLocale);
  useEffect(() => subscribeLocale(() => setState(getLocale())), []);
  return state;
}
