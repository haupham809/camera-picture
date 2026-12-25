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
import { createSessionTokens } from './src/platform/sessionTokens';
import { name as appName } from './app.json';

// Dựng một lần, ngoài component: App đòi kho token giữ nguyên tham chiếu.
const tokens = createSessionTokens();
const Root = () => createElement(App, { tokens });

AppRegistry.registerComponent(appName, () => Root);
