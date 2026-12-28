/**
 * Sổ khách hàng — client API, chuẩn hoá nhẹ, và hai bộ điều khiển không cần React.
 *
 * Chạy:
 *   cd preview && npx tsx clients-test.ts
 */

import {
  ApiClient,
  memoryTokenStore,
  toApiError,
  type Client,
  type ClientInput,
  type ClientPage,
  type Session,
  type SessionPage,
  type SessionSummary,
} from '@app/api/client';
import { toClientView, toSessionView } from '@app/screens/types';
import {
  ClientBook,
  ClientDetail,
  cleanClientInput,
  clientProblem,
  type ClientApi,
} from '@app/state/clientBook';

let passed = 0;
let failed = 0;

function check(name: string, ok: boolean, detail = '') {
  if (ok) {
    passed++;
    console.log(`  PASS  ${name}`);
  } else {
    failed++;
    console.log(`  FAIL  ${name}${detail ? ' — ' + detail : ''}`);
  }
}

function eq(name: string, got: unknown, want: unknown) {
  const [g, w] = [JSON.stringify(got), JSON.stringify(want)];
  check(name, g === w, `nhận ${g}, mong đợi ${w}`);
}

/** Đợi mọi việc đã sẵn sàng chạy xong. Không dựa vào thời gian thật. */
async function settle() {
  for (let i = 0; i < 5; i++) await new Promise<void>(r => setImmediate(r));
}

async function codeOf(p: Promise<unknown>): Promise<string> {
  try {
    await p;
    return 'không lỗi';
  } catch (e) {
    return toApiError(e).code;
  }
}

function gate<T = void>() {
  let open!: (v: T) => void;
  const wait = new Promise<T>(r => (open = r));
  return { wait, open };
}

interface Call {
  method: string;
  path: string;
  body: unknown;
}
type Handler = (c: Call) => unknown | Promise<unknown>;

class Reply {
  constructor(
    readonly status: number,
    readonly body?: unknown,
  ) {}
}
const fail = (status: number, code: string, message = '') => new Reply(status, { code, message });

function fakeClient(handler: Handler) {
  const calls: Call[] = [];
  const client = new ApiClient({
    baseUrl: 'http://x/',
    tokens: memoryTokenStore('tok'),
    fetchImpl: (async (url: string, init: RequestInit) => {
      const c: Call = {
        method: init.method!,
        path: url.replace('http://x', ''),
        body: init.body ? JSON.parse(String(init.body)) : undefined,
      };
      calls.push(c);
      const out = await handler(c);
      const r = out instanceof Reply ? out : new Reply(200, out);
      return new Response(r.body === undefined ? null : JSON.stringify(r.body), { status: r.status });
    }) as unknown as typeof fetch,
  });
  return { client, calls };
}

const CLIENT: Client = {
  ID: 'c1',
  UserID: 'u1',
  Name: 'Chị Lan',
  Phone: '0912345678',
  Email: 'lan@example.com',
  Note: 'Gọi trước',
  CreatedAt: '2026-08-24T10:00:00Z',
  UpdatedAt: '2026-08-24T10:00:00Z',
};

const INPUT: ClientInput = { name: ' Chị Lan ', phone: ' 0912.345.678 ', email: ' lan@example.com ', note: ' Ghi chú ' };

function sessionSummary(id: string, startedAt: string, shotCount = 2): SessionSummary {
  return {
    ID: id,
    UserID: 'u1',
    Name: `Buổi ${id}`,
    ClientName: 'Chị Lan',
    ClientID: 'c1',
    StartedAt: startedAt,
    Revision: 0,
    ShotCount: shotCount,
  };
}

// ---------------------------------------------------------------------------
// 1. Chuẩn hoá nhẹ ở app — không chặn số quốc tế/định dạng Việt Nam phổ biến
// ---------------------------------------------------------------------------
console.log('\nKiểm tra dữ liệu');
check('tên bắt buộc', clientProblem({ name: '   ', phone: '', email: '', note: '' }) !== null);
check('tên tối đa 120 ký tự', clientProblem({ name: 'a'.repeat(121), phone: '', email: '', note: '' }) !== null);
for (const phone of ['0912345678', '0912.345.678', '090-123-4567', '(028) 3822 1234', '+84 912 345 678', '+1 415 555 0100']) {
  check(`chấp nhận số ${phone}`, clientProblem({ name: 'A', phone, email: '', note: '' }) === null);
}
check('từ chối số có chữ', clientProblem({ name: 'A', phone: '0912abc', email: '', note: '' }) !== null);
check('từ chối số quá ngắn', clientProblem({ name: 'A', phone: '123', email: '', note: '' }) !== null);
check('chấp nhận email thường', clientProblem({ name: 'A', phone: '', email: 'a.b+c@sub.example.vn', note: '' }) === null);
check('từ chối email hỏng', clientProblem({ name: 'A', phone: '', email: 'khong-phai-email', note: '' }) !== null);
check('ghi chú tối đa 2000', clientProblem({ name: 'A', phone: '', email: '', note: 'x'.repeat(2001) }) !== null);
eq('bỏ khoảng trắng hai đầu', cleanClientInput(INPUT), {
  name: 'Chị Lan', phone: '0912.345.678', email: 'lan@example.com', note: 'Ghi chú',
});

// ---------------------------------------------------------------------------
// 2. ApiClient: đường dẫn, phương thức và thân đúng như server chờ
// ---------------------------------------------------------------------------
console.log('\nApiClient');
{
  const { client, calls } = fakeClient(c => {
    if (c.method === 'GET' && c.path.startsWith('/v1/clients?')) return { clients: [CLIENT], nextBefore: 'next' };
    if (c.method === 'GET' && /^\/v1\/clients\/[^/]+\/sessions/.test(c.path)) {
      return { sessions: [sessionSummary('s1', '2026-08-24T10:00:00Z')], nextBefore: '' };
    }
    if (c.method === 'GET' && c.path.startsWith('/v1/clients/')) return CLIENT;
    if (c.method === 'DELETE') return new Reply(204);
    if (c.method === 'PUT') return { ID: 's1', UserID: 'u1', Name: 'Buổi', ClientName: 'Chị Lan', ClientID: 'c1', StartedAt: '2026-08-24T10:00:00Z', Revision: 0 };
    if (c.path === '/v1/sessions') return { ID: 's1', UserID: 'u1', Name: 'Buổi', ClientName: '', StartedAt: '2026-08-24T10:00:00Z', Revision: 0 };
    if (c.path === '/v1/sessions/s1') return { ID: 's1', UserID: 'u1', Name: 'Buổi', ClientName: '', StartedAt: '2026-08-24T10:00:00Z', Revision: 0 };
    return CLIENT;
  });

  const page = await client.listClients({ limit: 10, before: 'b1', query: 'lan' });
  check('listClients trả trang', page.clients.length === 1 && page.nextBefore === 'next');
  check('listClients gửi query đúng', calls.at(-1)?.path === '/v1/clients?limit=10&before=b1&q=lan', calls.at(-1)?.path);
  await client.getClient('c1');
  check('getClient GET', calls.at(-1)?.method === 'GET' && calls.at(-1)?.path === '/v1/clients/c1');
  await client.createClient({ name: 'A', phone: '', email: '', note: '' });
  check('createClient POST body', calls.at(-1)?.method === 'POST' && calls.at(-1)?.path === '/v1/clients' &&
    (calls.at(-1)?.body as ClientInput).name === 'A');
  await client.updateClient('c1', INPUT);
  check('updateClient PATCH body', calls.at(-1)?.method === 'PATCH' && calls.at(-1)?.path === '/v1/clients/c1' &&
    (calls.at(-1)?.body as ClientInput).phone === ' 0912.345.678 ');
  await client.deleteClient('c1');
  check('deleteClient DELETE', calls.at(-1)?.method === 'DELETE' && calls.at(-1)?.path === '/v1/clients/c1');
  const sessions = await client.listClientSessions('c1');
  check('listClientSessions GET', calls.at(-1)?.path === '/v1/clients/c1/sessions' && sessions.sessions.length === 1);
  await client.attachClientSession('c1', 's1');
  check('attachClientSession PUT', calls.at(-1)?.method === 'PUT' && calls.at(-1)?.path === '/v1/clients/c1/sessions/s1');
  await client.detachClientSession('c1', 's1');
  check('detachClientSession DELETE', calls.at(-1)?.method === 'DELETE' && calls.at(-1)?.path === '/v1/clients/c1/sessions/s1');

  await client.createSession('Cưới', 'Tên tự do');
  const noClient = calls.at(-1)?.body as Record<string, unknown>;
  check('createSession không gắn khách: không gửi clientId', !('clientId' in noClient) && noClient.clientName === 'Tên tự do');
  await client.createSession('Cưới', undefined, new Date('2026-08-24T10:00:00Z'), 'c1');
  const withClient = calls.at(-1)?.body as Record<string, unknown>;
  check('createSession gắn khách: gửi clientId', withClient.clientId === 'c1' && !('clientName' in withClient));

  await client.renameSession('s1', 'Mới', 'Tự do');
  check('renameSession không truyền clientId: giữ liên kết (không có khoá)', !('clientId' in (calls.at(-1)?.body as Record<string, unknown>)));
  await client.renameSession('s1', 'Mới', '', 'c1');
  check('renameSession có clientId', (calls.at(-1)?.body as Record<string, unknown>).clientId === 'c1');
  await client.renameSession('s1', 'Mới', '', null);
  check('renameSession null: gửi clientId rỗng để gỡ', (calls.at(-1)?.body as Record<string, unknown>).clientId === '');
}

// ---------------------------------------------------------------------------
// 3. ClientBook: tải, tìm, tạo/sửa/xoá, không để câu trả lời cũ ghi đè
// ---------------------------------------------------------------------------
console.log('\nClientBook');
type FakeClientApi = ClientApi & {
  calls: { method: string; id?: string; input?: ClientInput; sessionId?: string }[];
  setClients: (list: Client[]) => void;
  setSessions: (list: SessionSummary[]) => void;
  failNext: (e: unknown | null) => void;
  hold: Promise<void> | null;
};

function fakeClientApi(initial: Client[]): FakeClientApi {
  let clients = [...initial];
  let sessions: SessionSummary[] = [];
  let failNext: unknown | null = null;
  const calls: FakeClientApi['calls'] = [];
  const api: FakeClientApi = {
    calls,
    setClients: list => { clients = [...list]; },
    setSessions: list => { sessions = [...list]; },
    failNext: e => { failNext = e; },
    hold: null,
    async listClients(opts?: { limit?: number; before?: string; query?: string }): Promise<ClientPage> {
      calls.push({ method: 'listClients' });
      await api.hold;
      if (failNext) { const e = failNext; failNext = null; throw e; }
      const q = (opts?.query ?? '').toLocaleLowerCase();
      return {
        clients: clients.filter(c => c.Name.toLocaleLowerCase().includes(q)),
        nextBefore: opts?.before || opts?.limit === 1 ? '' : '',
      };
    },
    async createClient(input: ClientInput): Promise<Client> {
      calls.push({ method: 'createClient', input });
      if (failNext) { const e = failNext; failNext = null; throw e; }
      const made: Client = { ...CLIENT, ID: `c${clients.length + 1}`, ...input };
      clients = [made, ...clients];
      return made;
    },
    async updateClient(id: string, input: ClientInput): Promise<Client> {
      calls.push({ method: 'updateClient', id, input });
      if (failNext) { const e = failNext; failNext = null; throw e; }
      const old = clients.find(c => c.ID === id) ?? CLIENT;
      return { ...old, ...input };
    },
    async deleteClient(id: string): Promise<void> {
      calls.push({ method: 'deleteClient', id });
      if (failNext) { const e = failNext; failNext = null; throw e; }
      clients = clients.filter(c => c.ID !== id);
    },
    async listClientSessions(id: string): Promise<SessionPage> {
      calls.push({ method: 'listClientSessions' });
      await api.hold;
      if (failNext) { const e = failNext; failNext = null; throw e; }
      return { sessions: sessions.filter(s => s.ClientID === id), nextBefore: '' };
    },
    async attachClientSession(clientId: string, sessionId: string): Promise<Session> {
      calls.push({ method: 'attachClientSession', id: clientId, sessionId });
      if (failNext) { const e = failNext; failNext = null; throw e; }
      return { ID: sessionId, UserID: 'u1', Name: 'Buổi', ClientName: 'Chị Lan', ClientID: clientId, StartedAt: '', Revision: 0 };
    },
    async detachClientSession(clientId: string, sessionId: string): Promise<void> {
      calls.push({ method: 'detachClientSession', id: clientId, sessionId });
      if (failNext) { const e = failNext; failNext = null; throw e; }
    },
  };
  return api;
}

{
  const api = fakeClientApi([CLIENT, { ...CLIENT, ID: 'c2', Name: 'Anh Đào' }]);
  const book = new ClientBook(api, 50, 0);
  await book.reload();
  check('tải danh sách và đánh dấu đã tải', book.getSnapshot().clients.length === 2 && book.getSnapshot().loaded);
  eq('đổi sang dạng màn hình', toClientView(book.getSnapshot().clients[0]!), {
    id: 'c1', name: 'Chị Lan', phone: '0912345678', email: 'lan@example.com', note: 'Gọi trước',
  });

  // Tìm kiếm chờ gõ xong rồi mới hỏi; kết quả từ khoá cũ về muộn không hiện.
  const beforeCalls = api.calls.length;
  book.search('a');
  book.search('đào');
  await new Promise(r => setTimeout(r, 5));
  await settle();
  check('gõ liền tay chỉ hỏi máy chủ một lần', api.calls.length === beforeCalls + 1, api.calls.length - beforeCalls);
  check('tìm thấy đúng khách', book.getSnapshot().clients.map(c => c.ID).join() === 'c2');
  const slow = gate();
  api.hold = slow.wait;
  book.search('lan');
  await new Promise(r => setTimeout(r, 5));
  await settle();
  api.hold = null;
  book.search('đào');
  slow.open();
  await new Promise(r => setTimeout(r, 5));
  await settle();
  check('câu trả lời cũ không ghi đè từ khoá mới', book.getSnapshot().clients.map(c => c.ID).join() === 'c2');
  book.search('');
  await new Promise(r => setTimeout(r, 5));
  await settle();

  // Tạo, sửa, xoá tại chỗ; form giữ dữ liệu khi lỗi (hàm ném lỗi).
  const made = await book.create(INPUT);
  check('tạo khách: gửi dữ liệu đã bỏ khoảng trắng', api.calls.at(-1)?.input?.name === 'Chị Lan');
  check('tạo khách: đứng đầu danh sách', book.getSnapshot().clients[0]?.ID === made.ID);
  const saved = await book.update(made.ID, { name: 'Tên mới', phone: '', email: '', note: '' });
  check('sửa khách: cập nhật tại chỗ, không nhân bản', book.getSnapshot().clients.filter(c => c.ID === made.ID).length === 1 &&
    book.getSnapshot().clients.find(c => c.ID === made.ID)?.Name === saved.Name);
  api.failNext(Object.assign(new Error('hỏng'), { name: 'ApiError', code: 'invalid_input', status: 400 }));
  check('tạo hỏng: ném lỗi cho form, danh sách cũ còn', (await codeOf(book.create(INPUT))) === 'invalid_input' &&
    book.getSnapshot().clients.some(c => c.ID === made.ID));
  await book.remove('c2');
  check('xoá khách: biến khỏi danh sách', !book.getSnapshot().clients.some(c => c.ID === 'c2'));
  api.failNext(Object.assign(new Error('mất'), { name: 'ApiError', code: 'not_found', status: 404 }));
  check('máy khác đã xoá trước: không phải lỗi', (await codeOf(book.remove('c2'))) === 'không lỗi');

  // Reload tải dở không làm khách vừa tạo biến mất.
  const mid = gate();
  api.hold = mid.wait;
  const stale = book.reload();
  await settle();
  api.hold = null;
  const extra = await book.create({ name: 'Khách mới', phone: '', email: '', note: '' });
  mid.open();
  await stale;
  await settle();
  check('reload tải dở không ghi đè khách vừa tạo', book.getSnapshot().clients.some(c => c.ID === extra.ID));

  // Lỗi tải giữ danh sách cũ và báo lỗi.
  api.failNext(Object.assign(new Error('sập'), { name: 'ApiError', code: 'internal', status: 500 }));
  await book.reload();
  check('tải hỏng: có lỗi, danh sách cũ còn', book.getSnapshot().error?.code === 'internal' && book.getSnapshot().clients.length > 0);
}

// ---------------------------------------------------------------------------
// 4. ClientDetail: buổi chụp của khách, gắn và gỡ
// ---------------------------------------------------------------------------
console.log('\nClientDetail');
{
  const api = fakeClientApi([CLIENT]);
  api.setSessions([sessionSummary('s1', '2026-08-24T10:00:00Z'), sessionSummary('s2', '2026-08-25T10:00:00Z')]);
  const detail = new ClientDetail(api, 'c1');
  await detail.reload();
  check('tải buổi chụp của khách', detail.getSnapshot().sessions.length === 2 && detail.getSnapshot().loaded);

  // Gắn buổi mới: gọi API rồi tải lại danh sách.
  const before = api.calls.length;
  await detail.attach('s3');
  check('gắn gọi PUT đúng khách và buổi', api.calls.slice(before).some(c => c.method === 'attachClientSession' && c.id === 'c1' && c.sessionId === 's3'));
  check('gắn xong tải lại danh sách', api.calls.slice(before).some(c => c.method === 'listClientSessions'));

  // Gỡ buổi: gọi DELETE rồi tải lại.
  const beforeDetach = api.calls.length;
  api.setSessions([sessionSummary('s2', '2026-08-25T10:00:00Z')]);
  await detail.detach('s1');
  check('gỡ gọi DELETE đúng cặp', api.calls.slice(beforeDetach).some(c => c.method === 'detachClientSession' && c.id === 'c1' && c.sessionId === 's1'));
  check('gỡ xong danh sách còn đúng buổi', detail.getSnapshot().sessions.map(s => s.ID).join() === 's2');
  api.failNext(Object.assign(new Error('mất'), { name: 'ApiError', code: 'not_found', status: 404 }));
  check('gỡ buổi đã bị gỡ trước: không phải lỗi', (await codeOf(detail.detach('s1'))) === 'không lỗi');

  // Lỗi tải: báo lỗi, không ném.
  api.failNext(Object.assign(new Error('sập'), { name: 'ApiError', code: 'internal', status: 500 }));
  await detail.reload();
  check('tải hỏng có lỗi', detail.getSnapshot().error?.code === 'internal');

  // Chuyển SessionSummary sang SessionView để màn hình chi tiết vẽ được.
  const view = toSessionView(sessionSummary('s1', '2026-08-24T10:00:00Z', 5));
  check('chuyển buổi chụp: giữ clientId và số ảnh', view.clientId === 'c1' && view.shots === 5 && view.client === 'Chị Lan');
}

console.log(`\n${passed} đạt, ${failed} hỏng`);
process.exit(failed > 0 ? 1 : 0);
