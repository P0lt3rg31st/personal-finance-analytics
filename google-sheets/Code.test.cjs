const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const { test } = require('node:test');
const { createContext, runInContext } = require('node:vm');

const source = readFileSync(join(__dirname, 'Code.gs'), 'utf8');
const base = 'https://finance.example.test';
const token = 'mock.header.signature';
const tokenKey = 'FINANCE_ACCESS_TOKEN';
const urlKey = 'FINANCE_API_URL';
const id = '12345678-0000-4000-8000-123456789abc';
const owner = 'owner@example.test';

class Sheet {
  constructor(name) {
    this.name = name;
    this.cells = new Map();
    this.formats = new Map();
    this.rows = 20;
    this.checkboxes = [];
  }

  getName() { return this.name; }
  getMaxRows() { return this.rows; }
  insertRowsAfter(row, count) {
    assert.equal(row, this.rows);
    this.rows += count;
  }
  setFrozenRows(count) { this.frozenRows = count; }

  getLastRow() {
    return Math.max(0, ...[...this.cells.keys()].map((key) => Number(key.split(':')[0])));
  }

  getRange(row, col, height = 1, width = 1) {
    if (typeof row === 'string') {
      const [, firstCol, firstRow, lastCol, lastRow] = /^([A-Z])(\d+)(?::([A-Z])(\d*)$)?$/.exec(row);
      const start = firstCol.charCodeAt(0) - 64;
      return this.getRange(Number(firstRow), start,
        lastCol ? Number(lastRow || this.rows) - Number(firstRow) + 1 : 1,
        lastCol ? lastCol.charCodeAt(0) - firstCol.charCodeAt(0) + 1 : 1);
    }
    assert.ok(row >= 1 && row + height - 1 <= this.rows);
    const keys = Array.from({ length: height }, (_, y) =>
      Array.from({ length: width }, (_, x) => `${row + y}:${col + x}`));
    const visit = (fn) => keys.forEach((line, y) => line.forEach((key, x) => fn(key, y, x)));
    return {
      getRow: () => row,
      getColumn: () => col,
      getNumRows: () => height,
      getNumColumns: () => width,
      getSheet: () => this,
      getValues: () => keys.map((line) => line.map((key) => this.cells.get(key) ?? '')),
      setValues: (values) => {
        assert.equal(values.length, height);
        assert.equal(values[0].length, width);
        visit((key, y, x) => {
          const value = values[y][x];
          if (value === '') this.cells.delete(key);
          else this.cells.set(key, value);
        });
      },
      setValue: (value) => this.getRange(row, col).setValues([[value]]),
      clearContent: () => visit((key) => this.cells.delete(key)),
      setNumberFormat: (format) => visit((key) => this.formats.set(key, format)),
      setDataValidation: (rule) => this.checkboxes.push({ row, col, height, rule }),
    };
  }
}

function fixture() {
  const toasts = [];
  const props = new Map();
  const sheets = new Map();
  const menu = new Map();
  const prompts = [];
  const calls = [];
  const responses = [];
  const triggers = [];
  const user = (email) => ({ getEmail: () => email });
  let locked = false;
  let effective = owner;
  let active = owner;
  let editorEmails = [];
  let flushes = 0;
  let menuTitle;
  const book = {
    getOwner: () => user(owner),
    getEditors: () => editorEmails.map(user),
    getSpreadsheetTimeZone: () => 'Europe/Helsinki',
    getSheetByName: (name) => sheets.get(name) || null,
    insertSheet: (name) => {
      assert.equal(sheets.has(name), false);
      const sheet = new Sheet(name);
      sheets.set(name, sheet);
      return sheet;
    },
    toast: (message) => toasts.push(message),
  };
  const menuBuilder = {
    addItem: (label, action) => { menu.set(label, action); return menuBuilder; },
    addSeparator: () => menuBuilder,
    addToUi: () => {},
  };
  const validationBuilder = {
    requireCheckbox: () => validationBuilder,
    setAllowInvalid: (allowed) => { assert.equal(allowed, false); return validationBuilder; },
    build: () => 'checkbox',
  };
  const ctx = createContext({
    Date,
    SpreadsheetApp: {
      getActiveSpreadsheet: () => book,
      flush: () => { assert.ok(locked); flushes++; },
      getUi: () => ({
        createMenu: (title) => { menuTitle = title; return menuBuilder; },
        ButtonSet: { OK_CANCEL: 'OK_CANCEL' },
        Button: { OK: 'OK' },
        prompt: (_, buttons) => {
          assert.equal(buttons, 'OK_CANCEL');
          assert.equal(locked, false);
          assert.ok(prompts.length, 'unexpected prompt');
          const value = prompts.shift();
          return { getSelectedButton: () => value === null ? 'CANCEL' : 'OK', getResponseText: () => value };
        },
      }),
      newDataValidation: () => validationBuilder,
    },
    PropertiesService: {
      getUserProperties: () => ({
        getProperty: (key) => props.get(key) ?? null,
        setProperty: (key, value) => props.set(key, value),
        deleteProperty: (key) => props.delete(key),
      }),
    },
    Session: { getEffectiveUser: () => user(effective), getActiveUser: () => user(active) },
    LockService: {
      getUserLock: () => ({
        tryLock: () => { if (locked) return false; locked = true; return true; },
        releaseLock: () => { assert.ok(locked); locked = false; },
      }),
    },
    Utilities: {
      formatDate: (value, timeZone, format) => {
        assert.equal(format, 'yyyy-MM-dd');
        const parts = new Intl.DateTimeFormat('en', {
          timeZone, year: 'numeric', month: '2-digit', day: '2-digit',
        }).formatToParts(value);
        return ['year', 'month', 'day'].map((type) => parts.find((part) => part.type === type).value).join('-');
      },
    },
    UrlFetchApp: {
      fetch: (url, options) => {
        assert.ok(locked);
        calls.push({ url, options });
        assert.ok(responses.length, 'unexpected HTTP request');
        const response = responses.shift();
        if (typeof response === 'function') return response();
        const [status, body] = response;
        return { getResponseCode: () => status, getContentText: () => typeof body === 'string' ? body : JSON.stringify(body) };
      },
    },
    ScriptApp: {
      EventType: { ON_EDIT: 'ON_EDIT' },
      getUserTriggers: (target) => { assert.equal(target, book); return triggers; },
      newTrigger: (name) => ({
        forSpreadsheet: (target) => {
          assert.equal(target, book);
          return { onEdit: () => ({ create: () => triggers.push({
            getHandlerFunction: () => name, getEventType: () => 'ON_EDIT',
          }) }) };
        },
      }),
    },
  });
  runInContext(source, ctx, { filename: 'Code.gs' });
  const run = (name) => ctx[name]();
  const ready = () => {
    run('setupSheets');
    props.set(urlKey, base);
    props.set(tokenKey, token);
  };
  const write = (sheet, row, values) => sheets.get(sheet).getRange(row, 1, 1, values.length).setValues([values]);
  const read = (sheet, row, col, width = 1) => sheets.get(sheet).getRange(row, col, 1, width).getValues()[0];
  const reportPeriod = (from = '2026-12-01', to = '2026-12-31') => {
    write('Report', 1, ['Начало периода', from]);
    write('Report', 2, ['Конец периода', to]);
  };
  const edit = (sheet, row, col, actor = owner, value = 'TRUE', triggerUid = 'test-trigger', width = 1) => {
    ctx.sendOnEdit({
      source: book, range: sheets.get(sheet).getRange(row, col, 1, width), value, triggerUid,
      user: actor === '' ? undefined : user(actor),
    });
  };
  return {
    run, ready, read, write, edit, reportPeriod, ctx, props, sheets, prompts, menu, calls, responses, toasts, triggers,
    get menuTitle() { return menuTitle; },
    get flushes() { return flushes; },
    set users({ effectiveEmail = owner, activeEmail = owner, editors = [] }) {
      effective = effectiveEmail;
      active = activeEmail;
      editorEmails = editors;
    },
  };
}

test('SHEET-01: menu, idempotent template, registration, private login, budget and report', () => {
  const f = fixture();
  f.run('onOpen');
  assert.equal(f.menuTitle, 'Личные расходы');
  for (const name of ['setupSheets', 'configureApi', 'registerAccount', 'loginAccount', 'logoutAccount',
    'sendBudgets', 'sendTransactions', 'refreshReport', 'installSendTrigger']) {
    assert.ok([...f.menu.values()].includes(name));
  }
  f.run('setupSheets');
  assert.deepEqual([...f.sheets.keys()], ['Transactions', 'Budgets', 'Report']);
  assert.equal(f.sheets.get('Transactions').checkboxes[0].col, 5);
  assert.equal(f.sheets.get('Budgets').checkboxes[0].rule, 'checkbox');
  f.write('Budgets', 2, ['food', '1000,05', true]);
  f.reportPeriod();
  f.run('setupSheets');
  assert.deepEqual(f.read('Budgets', 2, 1, 3), ['food', '1000,05', true]);
  assert.deepEqual(f.read('Report', 1, 2), ['2026-12-01']);

  for (const invalid of ['http://finance.example.test', 'https://localhost', base + '/subpath',
    'https://alice@finance.example.test', base + '?key=abc', base + ':65536', null]) {
    f.prompts.push(invalid);
    f.run('configureApi');
    assert.equal(f.props.size, 0);
  }
  f.prompts.push(' https://FINANCE.example.test/ ');
  f.run('configureApi');
  assert.equal(f.props.get(urlKey), base);

  const password = ' fixture password ';
  f.prompts.push(' demo@example.test ', password, 'demo@example.test', password);
  f.responses.push([201, { email: 'demo@example.test' }], [200, { access_token: token }]);
  f.run('registerAccount');
  assert.equal(f.props.has(tokenKey), false);
  f.run('loginAccount');
  assert.deepEqual([...f.props], [[urlKey, base], [tokenKey, token]]);
  for (const [index, action] of ['register', 'login'].entries()) {
    const { url, options } = f.calls[index];
    assert.equal(url, base + '/api/auth/' + action);
    assert.equal(options.contentType, 'application/json');
    assert.deepEqual(JSON.parse(options.payload), { email: 'demo@example.test', password });
    assert.equal(options.headers.Authorization, undefined);
  }

  f.responses.push([201, { category: 'food' }], [200, { total_minor: 0, categories: [
    { category: 'food', spent_minor: 0, limit_minor: 100005, usage_percent: 0 },
  ] }]);
  f.run('sendBudgets');
  f.run('refreshReport');
  assert.deepEqual(f.read('Budgets', 2, 3, 2), [false, 'Отправлено']);
  assert.deepEqual(JSON.parse(f.calls[2].options.payload), { category: 'food', limit_minor: 100005 });
  assert.equal(f.calls[3].url, base + '/api/reports/summary?from=2026-12-01&to=2026-12-31');
  assert.deepEqual(f.read('Report', 7, 1, 4), ['food', 0, 1000.05, 0]);
  for (const { url, options } of f.calls.slice(2)) {
    assert.ok(url.startsWith(base + '/'));
    assert.equal(options.headers.Authorization, 'Bearer ' + token);
    assert.equal(options.followRedirects, false);
    assert.equal(options.muteHttpExceptions, true);
  }

  f.write('Budgets', 3, ['food', 1500, true]);
  f.responses.push([200, { category: 'food' }]);
  f.run('sendBudgets');
  assert.deepEqual(f.read('Budgets', 3, 3, 2), [false, 'Отправлено']);
  const persisted = [...f.sheets.values()].flatMap((sheet) => [...sheet.cells.values()]).join('|') + f.toasts.join('|');
  assert.equal(persisted.includes(password) || persisted.includes(token), false);
  f.prompts.push(base + '/');
  f.run('configureApi');
  assert.equal(f.props.get(tokenKey), token);
  f.prompts.push('https://other.example.test');
  f.run('configureApi');
  assert.equal(f.props.has(tokenKey), false);
  f.props.set(tokenKey, token);
  f.run('logoutAccount');
  assert.equal(f.props.has(tokenKey), false);
});

test('SHEET-02: exact integer payloads, spreadsheet timezone and invalid row validation', () => {
  const f = fixture();
  f.ready();
  const date = new Date('2026-12-01T22:30:00Z');
  const amounts = [[300, '30000'], [0.1, '10'], ['0,01', '1'], ['92233720368547758.07', '9223372036854775807']];
  for (const [index, [amount]] of amounts.entries()) {
    f.write('Transactions', index + 2, [date, ' food ', amount, '', true]);
    f.responses.push([201, { id }]);
  }
  f.run('sendTransactions');
  for (const [index, [, minor]] of amounts.entries()) {
    const { options } = f.calls[index];
    assert.equal(options.payload, `{"amount_minor":${minor},"date":"2026-12-02","category":"food","description":""}`);
    assert.deepEqual(f.read('Transactions', index + 2, 5, 3), [false, 'Отправлено', id]);
  }

  const invalidRows = [
    [date, 'food', '1.001', ''], [date, 'food', 0, ''], [date, 'food', -1, ''],
    [date, 'food', '92233720368547758.08', ''], ['2026-02-29', 'food', 10, ''],
    ['0000-01-01', 'food', 10, ''], [date, ' ', 10, ''], [date, 'a'.repeat(101), 10, ''],
    [date, 'food', 10, 'a'.repeat(1001)], [date, 'food\0', 10, ''],
  ];
  invalidRows.forEach((row, index) => f.write('Transactions', index + 6, [...row, true]));
  f.run('sendTransactions');
  assert.equal(f.calls.length, amounts.length);
  invalidRows.forEach((_, index) => {
    const [checked, status, savedId] = f.read('Transactions', index + 6, 5, 3);
    assert.equal(checked, false);
    assert.ok(status.length);
    assert.equal(savedId, '');
  });
});

test('SHEET-02: 401 pauses the batch, re-login permits a manual retry, 409 can be corrected', () => {
  const f = fixture();
  f.ready();
  f.write('Transactions', 2, ['2026-12-01', 'food', 600, '', true]);
  f.write('Transactions', 3, ['2026-12-01', 'food', 200, '', true]);
  f.responses.push([401, { error: { code: 'UNAUTHENTICATED' } }]);
  f.run('sendTransactions');
  assert.equal(f.props.has(tokenKey), false);
  assert.deepEqual(f.read('Transactions', 2, 5, 2), [true, 'Сеанс истёк или недействителен. Войдите снова.']);
  assert.deepEqual(f.read('Transactions', 3, 5, 2), [true, '']);
  f.run('sendTransactions');
  assert.equal(f.calls.length, 1);

  f.prompts.push('demo@example.test', 'password-fixture');
  f.responses.push([200, { access_token: token }], [409, { error: { code: 'BUDGET_EXCEEDED' } }], [201, { id }]);
  f.run('loginAccount');
  f.run('sendTransactions');
  assert.deepEqual(f.read('Transactions', 2, 5, 3), [false, 'API: HTTP 409 BUDGET_EXCEEDED', '']);
  assert.deepEqual(f.read('Transactions', 3, 5, 3), [false, 'Отправлено', id]);
  f.write('Transactions', 2, ['2026-12-01', 'food', 300, '', true]);
  f.responses.push([201, { id }]);
  f.run('sendTransactions');
  assert.deepEqual(f.read('Transactions', 2, 5, 3), [false, 'Отправлено', id]);
  assert.equal(f.calls.length, 5);
});

test('SHEET-02: ambiguous POST outcomes require reconciliation and cannot replay on a new check', () => {
  const f = fixture();
  f.ready();
  const responses = [
    () => { throw new Error('socket error'); }, [504, 'Proxy timeout'],
    [307, 'Redirect'], [201, '{'], [201, {}],
  ];
  responses.forEach((_, index) => f.write('Transactions', index + 2, ['2026-12-01', 'food', 10, '', true]));
  f.responses.push(...responses);
  f.run('sendTransactions');
  responses.forEach((_, index) => {
    assert.deepEqual(f.read('Transactions', index + 2, 5, 3), [false, 'Результат неизвестен', '']);
    f.sheets.get('Transactions').getRange(index + 2, 5).setValue(true);
  });
  f.write('Transactions', 7, ['2026-12-01', 'food', 10, '', true, 'Отправляется']);
  f.run('sendTransactions');
  assert.equal(f.calls.length, responses.length);
  assert.deepEqual(f.read('Transactions', 7, 5, 2), [false, 'Отправляется']);
});

test('SHEET-02: reports preserve large amounts, suppress formulas, format percentages and clear stale rows', () => {
  const f = fixture();
  f.ready();
  f.reportPeriod(new Date('2026-11-30T22:30:00Z'));
  f.responses.push([200, '{"total_minor":9223372036854775807,"categories":[' +
    '{"category":"=1+1", "spent_minor":9223372036854775807, "limit_minor":null,"usage_percent":null},' +
    '{"category":"\\"total_minor\\":42","spent_minor":0,"limit_minor":100000,"usage_percent":150}]}']);
  f.run('refreshReport');
  assert.ok(f.calls[0].url.endsWith('from=2026-12-01&to=2026-12-31'));
  assert.deepEqual(f.read('Report', 4, 2), ["'92233720368547758.07"]);
  assert.deepEqual(f.read('Report', 7, 1, 4), ["'=1+1", "'92233720368547758.07", '', '']);
  assert.deepEqual(f.read('Report', 8, 1, 4), ['"total_minor":42', 0, 1000, 1.5]);
  assert.equal(f.sheets.get('Report').formats.get('8:4'), '0.00%');

  f.responses.push([200, { total_minor: 0, categories: [] }]);
  f.run('refreshReport');
  assert.deepEqual(f.read('Report', 7, 1, 4), ['', '', '', '']);
  assert.deepEqual(f.read('Report', 4, 2), [0]);
  f.reportPeriod('2026-12-31', '2026-12-01');
  f.run('refreshReport');
  assert.equal(f.calls.length, 2);
  assert.deepEqual(f.read('Report', 4, 2), ['']);
  assert.match(f.read('Report', 3, 2)[0], /позже/);

  f.reportPeriod();
  f.responses.push([401, '']);
  f.run('refreshReport');
  assert.equal(f.props.has(tokenKey), false);
  assert.match(f.read('Report', 3, 2)[0], /Войдите снова/);
});

test('SHEET-03: one owner trigger, one POST under overlapping menu call, no replay of a saved ID', () => {
  const f = fixture();
  f.ready();
  f.run('installSendTrigger');
  f.run('installSendTrigger');
  assert.equal(f.triggers.length, 1);
  f.write('Transactions', 2, ['2026-12-01', 'food', 300, '', true]);
  f.edit('Transactions', 2, 4);
  f.edit('Transactions', 2, 5, owner, 'FALSE');
  f.edit('Transactions', 2, 5, owner, 'TRUE', '');
  f.edit('Transactions', 2, 5, owner, 'TRUE', 'test-trigger', 2);
  assert.equal(f.calls.length, 0);
  const previousFlushes = f.flushes;
  f.responses.push(() => {
    assert.equal(f.flushes, previousFlushes + 1);
    assert.deepEqual(f.read('Transactions', 2, 5, 3), [false, 'Отправляется', '']);
    f.run('sendTransactions');
    assert.match(f.toasts.at(-1), /ещё выполняется/);
    return { getResponseCode: () => 201, getContentText: () => JSON.stringify({ id }) };
  });
  f.edit('Transactions', 2, 5);
  f.run('sendTransactions');
  assert.deepEqual(f.read('Transactions', 2, 5, 3), [false, 'Отправлено', id]);

  f.write('Transactions', 2, ['2026-12-01', 'food', 300, '', true, '', id]);
  f.edit('Transactions', 2, 5);
  assert.equal(f.calls.length, 1);
  assert.deepEqual(f.read('Transactions', 2, 5, 3), [false, '', id]);

  f.write('Budgets', 2, ['food', 1000, true]);
  f.responses.push([201, { category: 'food' }]);
  f.edit('Budgets', 2, 3);
  f.write('Budgets', 2, ['food', 1000, true, 'Отправлено']);
  f.run('sendBudgets');
  assert.equal(f.calls.length, 2);
});

test('SHEET-03: other Google users and unconfirmed editors cannot submit as the owner', () => {
  const f = fixture();
  f.ready();
  f.write('Transactions', 2, ['2026-12-01', 'food', 100, '', true]);
  f.users = { effectiveEmail: 'other@example.test' };
  f.run('sendTransactions');
  f.run('installSendTrigger');
  assert.match(f.toasts.at(-1), /владельцу/);
  f.users = { editors: ['other@example.test'] };
  f.run('installSendTrigger');
  f.edit('Transactions', 2, 5);
  assert.match(f.toasts.at(-1), /только владельцу/);
  f.users = { activeEmail: '' };
  f.edit('Transactions', 2, 5, '');
  assert.match(f.toasts.at(-1), /подтвердить правку/);
  f.edit('Transactions', 2, 5, 'other@example.test');
  assert.equal(f.calls.length, 0);
  assert.equal(f.triggers.length, 0);
  assert.deepEqual(f.read('Transactions', 2, 5, 3), [true, '', '']);
});

test('SHEET-04: simulated demo uses the same period, shows 500 RUB and 50%, rejects 600 RUB', () => {
  const f = fixture();
  f.ready();
  f.reportPeriod();
  f.write('Budgets', 2, ['food', 1000, true]);
  f.write('Transactions', 2, ['2026-12-02', 'food', 300, '', true]);
  f.write('Transactions', 3, ['2026-12-03', 'food', 200, '', true]);
  const report = { total_minor: 50000, categories: [
    { category: 'food', spent_minor: 50000, limit_minor: 100000, usage_percent: 50 },
  ] };
  f.responses.push([201, { category: 'food' }], [201, { id }], [201, { id }],
    [200, report], [200, report], [409, { error: { code: 'BUDGET_EXCEEDED' } }], [200, report]);
  f.run('sendBudgets');
  f.run('sendTransactions');
  f.run('refreshReport');
  f.run('refreshReport');
  f.write('Transactions', 4, ['2026-12-04', 'food', 600, '', true]);
  f.run('sendTransactions');
  f.run('refreshReport');

  assert.deepEqual(f.read('Report', 4, 2), [500]);
  assert.deepEqual(f.read('Report', 7, 1, 4), ['food', 500, 1000, 0.5]);
  assert.deepEqual(f.read('Transactions', 4, 5, 3), [false, 'API: HTTP 409 BUDGET_EXCEEDED', '']);
  const requests = f.calls.filter(({ options }) => options.method === 'get');
  assert.equal(requests.length, 3);
  assert.ok(requests.every(({ url }) => url === base + '/api/reports/summary?from=2026-12-01&to=2026-12-31'));
  assert.equal(f.responses.length, 0);
});
