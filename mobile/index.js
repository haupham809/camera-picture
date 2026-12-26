/**
 * Điểm vào của ứng dụng trên máy thật.
 *
 * Bản xem trước trên trình duyệt KHÔNG đi qua file này — nó mount App trực tiếp
 * (xem preview/src/main.tsx). Giữ file này mỏng để hai đường không trôi lệch:
 * mọi thứ có ý nghĩa phải nằm trong src/App.tsx.
 */
import { createElement } from 'react';
import { AppRegistry } from 'react-native';
import { App } from './src/App';
import { readAppInfo } from './src/platform/appInfo';
import { createPurchases } from './src/platform/purchases';
import { createSessionTokens } from './src/platform/sessionTokens';
import { nativeOidc } from './src/platform/signIn';
import { name as appName } from './app.json';

// Dựng một lần, ngoài component: App đòi các đối tượng này giữ nguyên tham chiếu.
const tokens = createSessionTokens();
const purchases = createPurchases();
const { apiBaseUrl, version } = readAppInfo();
const Root = () => createElement(App, { tokens, oidc: nativeOidc, purchases, baseUrl: apiBaseUrl, version });

AppRegistry.registerComponent(appName, () => Root);
