// Прогон Code.gs в node с моками SpreadsheetApp / UrlFetchApp / PropertiesService / Utilities.
// UrlFetchApp ходит на настоящий Gateway (BASE_URL, по умолчанию http://localhost:8080) через curl.
//   BASE_URL=http://localhost:8080 node google-sheets/test/code.test.js
const assert = require('assert');
const same = (a, b) => assert.strictEqual(JSON.stringify(a), JSON.stringify(b)); // массивы из vm-контекста имеют другой прототип
const fs = require('fs');
const path = require('path');
const vm = require('vm');
const { execFileSync } = require('child_process');

const BASE_URL = process.env.BASE_URL || 'http://localhost:8080';

// --- мок листов ---------------------------------------------------------
function makeSheet(name, rows) {
  const cells = {}; // "r,c" -> value
  rows.forEach((row, r) => row.forEach((v, c) => { cells[`${r + 1},${c + 1}`] = v; }));
  const sheet = {
    name, cells,
    getLastRow() { return Math.max(0, ...Object.keys(cells).map((k) => Number(k.split(',')[0]))); },
    getRange(r, c, nr = 1, nc = 1) {
      return {
        getValues() {
          const out = [];
          for (let i = 0; i < nr; i++) { const row = []; for (let j = 0; j < nc; j++) row.push(cells[`${r + i},${c + j}`] ?? ''); out.push(row); }
          return out;
        },
        setValue(v) { cells[`${r},${c}`] = v; return this; },
        setValues(vs) { vs.forEach((row, i) => row.forEach((v, j) => { cells[`${r + i},${c + j}`] = v; })); return this; },
        setFontWeight() { return this; }, setNumberFormat() { return this; },
        setBackground(color) { cells[`bg:${r},${c}`] = color; return this; },
      };
    },
    clearContents() { Object.keys(cells).forEach((k) => { if (!k.startsWith('bg:')) delete cells[k]; }); return this; },
    clearFormats() { return this; }, setFrozenRows() {},
    get(r, c) { return cells[`${r},${c}`]; },
  };
  return sheet;
}

const email = `sheet-${Date.now()}@example.com`;
const sheets = {
  'Настройки': makeSheet('Настройки', [[ 'Адрес API', BASE_URL ], [ 'Email', email ], [ 'Период с', '2026-12-01' ], [ 'Период по', '2026-12-31' ], [ 'Статус', '' ]]),
  'Транзакции': makeSheet('Транзакции', [
    [ 'Дата', 'Категория', 'Сумма', 'Описание', 'Статус' ],
    [ '2026-12-05', 'sheet-food', -1200, 'Продукты', '' ],
    [ '07.12.2026', 'sheet-food', '-2 300,50', 'Ресторан', '' ],
    [ '2026-12-08', 'sheet-food', -2000, 'Не влезает в бюджет 5000', '' ],
    [ 'вчера', 'sheet-food', -1, 'Плохая дата', '' ],
    [ '2026-12-10', 'sheet-salary', 100000, 'Зарплата', '' ],
  ]),
  'Бюджеты': makeSheet('Бюджеты', [[ 'Категория', 'Лимит', 'Статус' ], [ 'sheet-food', 5000, '' ], [ 'sheet-bad', -5, '' ]]),
  'Отчёт': makeSheet('Отчёт', []),
};
const alerts = [];
const toasts = [];
const props = {};
let prompts = ['sheet-password-1'];

const sandbox = {
  module: { exports: {} },
  SpreadsheetApp: {
    getUi: () => ({
      ButtonSet: { OK: 'OK', OK_CANCEL: 'OK_CANCEL' }, Button: { OK: 'OK' },
      alert: (...a) => alerts.push(a.join(' | ')),
      prompt: () => ({ getSelectedButton: () => 'OK', getResponseText: () => prompts.shift() }),
      createMenu: () => ({ addItem() { return this; }, addSeparator() { return this; }, addToUi() {} }),
    }),
    getActiveSpreadsheet: () => ({
      getSheetByName: (n) => sheets[n] || null,
      insertSheet: (n) => (sheets[n] = makeSheet(n, [])),
      toast: (t) => toasts.push(t),
    }),
  },
  PropertiesService: { getUserProperties: () => ({
    getProperty: (k) => props[k] ?? null, setProperty: (k, v) => { props[k] = v; }, deleteProperty: (k) => { delete props[k]; },
  }) },
  Session: { getScriptTimeZone: () => 'Europe/Moscow' },
  Utilities: {
    formatDate: (d) => d.toISOString().slice(0, 10),
    parseCsv: (text) => text.trim().split('\n').map((l) => l.split(',')),
  },
  UrlFetchApp: { fetch(url, params) {
    const args = ['-sS', '-X', params.method.toUpperCase(), '-w', '\n%{http_code}'];
    Object.entries(params.headers || {}).forEach(([k, v]) => args.push('-H', `${k}: ${v}`));
    if (params.contentType) args.push('-H', `Content-Type: ${params.contentType}`);
    if (params.payload !== undefined) args.push('--data-binary', params.payload);
    args.push(url);
    const out = execFileSync('curl', args, { encoding: 'utf8' });
    const i = out.lastIndexOf('\n');
    return { getResponseCode: () => Number(out.slice(i + 1)), getContentText: () => out.slice(0, i) };
  } },
};
vm.createContext(sandbox);
vm.runInContext(fs.readFileSync(path.join(__dirname, '..', 'Code.gs'), 'utf8'), sandbox);
const api = sandbox.module.exports;

// --- чистые функции -------------------------------------------------------
assert.strictEqual(api.normalizeDate_('07.12.2026', 'x'), '2026-12-07');
assert.strictEqual(api.normalizeDate_('2026-12-07', 'x'), '2026-12-07');
assert.strictEqual(api.normalizeDate_(new Date('2026-12-07T00:00:00Z'), 'x'), '2026-12-07');
assert.strictEqual(api.normalizeDate_('вчера', 'x'), null);
assert.strictEqual(api.parseAmount_('-2 300,50'), -2300.5);
assert.strictEqual(api.parseAmount_('abc'), null);
assert.strictEqual(api.parseAmount_(''), null);
assert.ok(api.parseTransactionRow_(['2026-12-01', '', 5, '', ''], 'x').error.includes('категория'));
assert.ok(api.parseTransactionRow_(['2026-12-01', 'a', 0, '', ''], 'x').error.includes('сумма'));
assert.strictEqual(
  api.buildCsv_([{ payload: { date: '2026-12-01', amount: -5, category: 'a,b', description: 'say "hi"' } }]),
  'date,amount,category,description\n2026-12-01,-5,"a,b","say ""hi"""\n');
const rep = api.reportToRows_({ income: 10, expenses: 4, balance: 6, categories: [
  { category: 'a', total: -4, expenses: 4, budget_limit: 8, budget_used_percent: 50 }, { category: 'b', total: 10, expenses: 0 } ] });
same(rep.rows[1], ['a', -4, 4, 8, 0.5]);
same(rep.rows[2], ['b', 10, 0, '', '']);

// --- сценарий против настоящего Gateway ------------------------------------
(async () => {
  // без токена скрипт не ходит в сеть и объясняет, что делать
  api.sendTransactions();
  assert.ok(alerts.pop().includes('Войти'), 'без токена должно быть понятное сообщение');

  api.register();
  assert.ok(props.ACCESS_TOKEN, 'токен должен сохраниться');
  assert.ok(sheets['Настройки'].get(5, 2).includes(email));

  api.saveBudgets();
  assert.strictEqual(sheets['Бюджеты'].get(2, 3), 'Сохранено');
  assert.ok(sheets['Бюджеты'].get(3, 3).startsWith('Ошибка'), 'отрицательный лимит отклоняется на стороне скрипта');

  api.sendTransactions();
  const st = (r) => sheets['Транзакции'].get(r, 5);
  assert.ok(st(2).startsWith('Отправлено'), st(2));
  assert.ok(st(3).startsWith('Отправлено'), st(3));
  assert.ok(st(4).includes('превышен лимит'), st(4));
  assert.ok(st(5).includes('дата'), st(5));
  assert.ok(st(6).startsWith('Отправлено'), st(6));
  // повторная отправка не дублирует уже отправленные строки
  api.sendTransactions();
  assert.ok(toasts.pop().includes('Отправлено: 0'), 'повтор не должен отправлять ничего нового, кроме ошибочных');

  api.loadReport();
  const report = sheets['Отчёт'];
  assert.strictEqual(report.get(1, 1), 'Категория');
  const food = [2, 3, 4].map((r) => [report.get(r, 1), report.get(r, 2), report.get(r, 4), report.get(r, 5)]).find((x) => x[0] === 'sheet-food');
  same(food.slice(1), [-3500.5, 5000, 0.7001]);
  assert.strictEqual(report.get(5, 1), 'Доходы за период');
  assert.strictEqual(report.get(5, 2), 100000);

  api.exportCsv();
  assert.ok(sheets['Экспорт'].get(2, 3), 'экспорт заполнил лист');

  // CSV-импорт: новая строка проходит, строка сверх лимита отклоняется с номером строки
  const tx = sheets['Транзакции'];
  tx.cells['7,1'] = '2026-12-11'; tx.cells['7,2'] = 'sheet-food'; tx.cells['7,3'] = -100; tx.cells['7,4'] = 'Кофе';
  tx.cells['8,1'] = '2026-12-12'; tx.cells['8,2'] = 'sheet-food'; tx.cells['8,3'] = -90000; tx.cells['8,4'] = 'Слишком много';
  api.importTransactionsCsv();
  assert.ok(tx.get(7, 5).startsWith('Отправлено'), tx.get(7, 5));
  assert.ok(tx.get(8, 5).includes('budget exceeded'), tx.get(8, 5));

  // повторный вход тем же паролем работает
  prompts = ['sheet-password-1']; api.login();
  assert.ok(props.ACCESS_TOKEN);
  // неверный пароль: токен не меняется, пользователь видит причину
  const before = props.ACCESS_TOKEN; prompts = ['wrong-password-1']; api.login();
  assert.strictEqual(props.ACCESS_TOKEN, before);
  assert.ok(alerts.pop().includes('401'));
  // испорченный токен: 401 -> токен удалён, просьба войти заново
  props.ACCESS_TOKEN = 'garbage'; api.loadReport();
  assert.ok(alerts.pop().includes('Войти') && !props.ACCESS_TOKEN);
  console.log('OK: Code.gs прошёл все проверки против', BASE_URL);
})().catch((e) => { console.error('FAIL:', e); process.exit(1); });
