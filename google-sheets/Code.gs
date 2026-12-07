/** @OnlyCurrentDoc */

const API_URL = 'FINANCE_API_URL';
const API_TOKEN = 'FINANCE_ACCESS_TOKEN';
const SENDING = 'Отправляется';
const SENT = 'Отправлено';
const UNKNOWN = 'Результат неизвестен';
const ROWS = {
  Transactions: {
    headers: ['Дата', 'Категория', 'Сумма, ₽', 'Описание', 'Отправить', 'Статус', 'ID'],
    checkbox: 5,
    path: '/api/transactions',
    success: [201],
  },
  Budgets: {
    headers: ['Категория', 'Лимит, ₽', 'Отправить', 'Статус'],
    checkbox: 3,
    path: '/api/budgets',
    success: [200, 201],
  },
};
const REPORT_HEADERS = ['Категория', 'Расход, ₽', 'Лимит, ₽', 'Использование'];
const REPORT_FIRST_ROW = 7;
const MAX_MINOR = '9223372036854775807';
const MONEY_FORMAT = '0.00';

function onOpen() {
  SpreadsheetApp.getUi().createMenu('Личные расходы')
    .addItem('Подготовить листы', 'setupSheets')
    .addItem('Настроить HTTPS API', 'configureApi')
    .addSeparator()
    .addItem('Зарегистрироваться', 'registerAccount')
    .addItem('Войти', 'loginAccount')
    .addItem('Выйти', 'logoutAccount')
    .addSeparator()
    .addItem('Отправить бюджеты', 'sendBudgets')
    .addItem('Отправить расходы', 'sendTransactions')
    .addItem('Обновить отчёт', 'refreshReport')
    .addItem('Включить отправку по отметке', 'installSendTrigger')
    .addToUi();
}

function setupSheets() {
  runMenu_((book) => withUserLock_(() => {
    const checkbox = SpreadsheetApp.newDataValidation().requireCheckbox().setAllowInvalid(false).build();
    for (const [name, config] of Object.entries(ROWS)) {
      const sheet = prepareSheet_(book, name, 1, config.headers);
      sheet.setFrozenRows(1);
      sheet.getRange(2, config.checkbox, sheet.getMaxRows() - 1).setDataValidation(checkbox);
      if (name === 'Transactions') {
        sheet.getRange('A2:A').setNumberFormat('yyyy-mm-dd');
      }
    }

    const report = prepareSheet_(book, 'Report', 6, REPORT_HEADERS);
    report.getRange('A1:A4').setValues([['Начало периода'], ['Конец периода'], ['Статус'], ['Итого, ₽']]);
    report.getRange('B1:B2').setNumberFormat('yyyy-mm-dd');
    report.getRange('B4').setNumberFormat(MONEY_FORMAT);
    return 'Листы готовы.';
  }));
}

function configureApi() {
  runMenu_(() => {
    const input = prompt_('Введите публичный HTTPS-адрес Gateway, например https://finance.example.com');
    if (input === null) return;
    const url = normalizeUrl_(input);
    return withUserLock_(() => {
      const properties = userProperties_();
      if (url !== properties.getProperty(API_URL)) {
        properties.deleteProperty(API_TOKEN);
        properties.setProperty(API_URL, url);
      }
      return 'Адрес сохранён. Для нового адреса войдите заново.';
    });
  });
}

function registerAccount() {
  runMenu_(() => authenticate_(false));
}

function loginAccount() {
  runMenu_(() => authenticate_(true));
}

function logoutAccount() {
  runMenu_(() => withUserLock_(() => {
    userProperties_().deleteProperty(API_TOKEN);
    return 'Вы вышли из API.';
  }));
}

function authenticate_(login) {
  const url = apiUrl_();
  const email = prompt_('Email');
  if (email === null) return;
  const password = prompt_('Пароль API');
  if (password === null) return;
  return withUserLock_(() => {
    if (url !== apiUrl_()) throw new Error('Адрес API изменился. Повторите ввод.');
    const path = login ? '/api/auth/login' : '/api/auth/register';
    const body = request_(path, [login ? 200 : 201], JSON.stringify({ email: email.trim(), password }), false);
    if (!login) return 'Аккаунт создан. Выберите «Войти».';
    if (typeof body?.access_token !== 'string' ||
        !/^[\w-]+\.[\w-]+\.[\w-]+$/.test(body.access_token)) throw invalidResponse_();
    userProperties_().setProperty(API_TOKEN, body.access_token);
    return 'Вход выполнен.';
  });
}

function sendBudgets() {
  runMenu_((book) => sendRows_(book, 'Budgets'));
}

function sendTransactions() {
  runMenu_((book) => sendRows_(book, 'Transactions'));
}

function installSendTrigger() {
  runMenu_((book) => withUserLock_(() => {
    requirePersonalSheet_(book);
    requireSheet_(book, 'Transactions', 1, ROWS.Transactions.headers);
    requireSheet_(book, 'Budgets', 1, ROWS.Budgets.headers);
    apiToken_();
    const installed = ScriptApp.getUserTriggers(book).some((trigger) =>
      trigger.getHandlerFunction() === 'sendOnEdit' && trigger.getEventType() === ScriptApp.EventType.ON_EDIT);
    if (!installed) ScriptApp.newTrigger('sendOnEdit').forSpreadsheet(book).onEdit().create();
    return 'Отправка по отметке включена.';
  }));
}

function sendOnEdit(event) {
  if (!event?.triggerUid || (event.value !== 'TRUE' && event.value !== true)) return;
  const range = event.range;
  const name = range.getSheet().getName();
  if (!Object.prototype.hasOwnProperty.call(ROWS, name) || range.getColumn() !== ROWS[name].checkbox ||
      range.getRow() < 2 || range.getNumRows() !== 1 || range.getNumColumns() !== 1) return;

  const book = event.source;
  try {
    const owner = requirePersonalSheet_(book);
    const editor = event.user?.getEmail() || Session.getActiveUser().getEmail();
    if (editor !== owner) throw new Error('Не удалось подтвердить правку владельца. Используйте меню.');
    sendRows_(book, name, range.getRow());
  } catch (error) {
    book.toast(error.message, 'Личные расходы', 8);
  }
}

function sendRows_(book, name, rowNumber) {
  return withUserLock_(() => {
    const config = ROWS[name];
    const sheet = requireSheet_(book, name, 1, config.headers);
    const last = rowNumber || sheet.getLastRow();
    let sent = 0;
    let failed = 0;
    for (let row = rowNumber || 2; row <= last; row++) {
      const values = sheet.getRange(row, 1, 1, config.headers.length).getValues()[0];
      const [checked, status, id] = values.slice(config.checkbox - 1);
      if (checked !== true) continue;
      const result = sheet.getRange(row, config.checkbox, 1, config.headers.length - config.checkbox + 1);
      const setResult = (newStatus, newId = '', keepChecked = false) => {
        result.setValues([name === 'Transactions' ? [keepChecked, newStatus, newId] : [keepChecked, newStatus]]);
      };
      if (id || [SENT, SENDING, UNKNOWN].includes(status)) {
        setResult(status, id);
        continue;
      }

      let payload;
      try {
        payload = rowPayload_(book, name, values);
        apiUrl_();
        apiToken_();
      } catch (error) {
        setResult(error.message, '', Boolean(error.loginRequired));
        if (error.loginRequired) throw error;
        failed++;
        continue;
      }

      // Persist before POST so a stopped execution cannot cause an automatic replay.
      setResult(SENDING);
      SpreadsheetApp.flush();
      let response;
      try {
        response = request_(config.path, config.success, payload);
        if (name === 'Transactions') {
          if (typeof response?.id !== 'string' ||
              !/^[a-f\d]{8}(?:-[a-f\d]{4}){3}-[a-f\d]{12}$/i.test(response.id)) throw invalidResponse_();
        } else if (typeof response?.category !== 'string') {
          throw invalidResponse_();
        }
      } catch (error) {
        if (error.loginRequired) {
          setResult(error.message, '', true);
          throw error;
        }
        setResult(error.uncertain ? UNKNOWN : error.message);
        failed++;
        continue;
      }
      setResult(SENT, response.id);
      sent++;
    }
    return `Отправлено: ${sent}. Проверьте статус строк: ${failed}.`;
  });
}

function rowPayload_(book, name, values) {
  if (name === 'Budgets') {
    const category = category_(values[0]);
    return `{"category":${JSON.stringify(category)},"limit_minor":${rublesToMinor_(values[1])}}`;
  }
  const fields = {
    date: calendarDate_(values[0], book.getSpreadsheetTimeZone()),
    category: category_(values[1]),
    description: values[3],
  };
  if (typeof fields.description !== 'string' || [...fields.description].length > 1000 ||
      fields.description.includes('\0')) throw new Error('Описание: текст до 1000 символов.');
  // Insert the validated digits as a JSON integer without converting them to Number.
  return `{"amount_minor":${rublesToMinor_(values[2])},${JSON.stringify(fields).slice(1)}`;
}

function refreshReport() {
  runMenu_((book) => withUserLock_(() => {
    const sheet = requireSheet_(book, 'Report', 6, REPORT_HEADERS);
    try {
      const dates = sheet.getRange('B1:B2').getValues();
      const timeZone = book.getSpreadsheetTimeZone();
      const from = calendarDate_(dates[0][0], timeZone);
      const to = calendarDate_(dates[1][0], timeZone);
      if (from > to) throw new Error('Начало периода позже конца.');
      const body = request_(`/api/reports/summary?from=${from}&to=${to}`, [200], undefined, true, parseReport_);
      const total = reportMoney_(body?.total_minor);
      if (!Array.isArray(body.categories)) throw invalidResponse_();
      const rows = body.categories.map((row) => {
        if (typeof row?.category !== 'string' ||
            (row.usage_percent !== null && (!Number.isFinite(row.usage_percent) || row.usage_percent < 0))) {
          throw invalidResponse_();
        }
        const category = /^[=']/.test(row.category) ? "'" + row.category : row.category;
        return [category, reportMoney_(row.spent_minor), row.limit_minor === null ? '' : reportMoney_(row.limit_minor),
          row.usage_percent === null ? '' : row.usage_percent / 100];
      });

      clearReport_(sheet);
      sheet.getRange('B4').setValue(total);
      if (rows.length) {
        const missingRows = REPORT_FIRST_ROW + rows.length - 1 - sheet.getMaxRows();
        if (missingRows > 0) sheet.insertRowsAfter(sheet.getMaxRows(), missingRows);
        sheet.getRange(REPORT_FIRST_ROW, 2, rows.length, 2).setNumberFormat(MONEY_FORMAT);
        sheet.getRange(REPORT_FIRST_ROW, 4, rows.length).setNumberFormat('0.00%');
        sheet.getRange(REPORT_FIRST_ROW, 1, rows.length, 4).setValues(rows);
      }
      sheet.getRange('B3').setValue(`Отчёт за ${from} — ${to}`);
      return 'Отчёт обновлён.';
    } catch (error) {
      clearReport_(sheet);
      sheet.getRange('B3').setValue(error.message);
      throw error;
    }
  }));
}

function clearReport_(sheet) {
  const last = sheet.getLastRow();
  sheet.getRange('B4').clearContent();
  if (last >= REPORT_FIRST_ROW) {
    sheet.getRange(REPORT_FIRST_ROW, 1, last - REPORT_FIRST_ROW + 1, 4).clearContent();
  }
}

function request_(path, success, payload, authenticated = true, parse = JSON.parse) {
  const url = apiUrl_() + path;
  const options = {
    method: payload === undefined ? 'get' : 'post',
    headers: { Accept: 'application/json' },
    muteHttpExceptions: true,
    followRedirects: false,
  };
  if (authenticated) options.headers.Authorization = 'Bearer ' + apiToken_();
  if (payload !== undefined) {
    options.contentType = 'application/json';
    options.payload = payload;
  }

  let status;
  let raw;
  try {
    const response = UrlFetchApp.fetch(url, options);
    status = response.getResponseCode();
    if (status !== 401 || !authenticated) raw = response.getContentText();
  } catch (_) {
    throw Object.assign(new Error('Связь с API прервана.'), { uncertain: true });
  }
  if (status === 401 && authenticated) {
    userProperties_().deleteProperty(API_TOKEN);
    throw loginRequired_('Сеанс истёк или недействителен. Войдите снова.');
  }
  if (success.includes(status)) {
    try {
      return parse(raw);
    } catch (_) {
      throw invalidResponse_();
    }
  }

  let code;
  try {
    code = JSON.parse(raw)?.error?.code;
  } catch (_) {
    // A reverse proxy may return a non-JSON error.
  }
  const message = typeof code === 'string' && /^[A-Z][A-Z_]{0,40}$/.test(code) ? ` ${code}` : '';
  throw Object.assign(new Error(`API: HTTP ${status}${message}`), { uncertain: status < 400 || status >= 500 });
}

function parseReport_(raw) {
  // Consume whole JSON strings so a category containing a field name is left intact.
  const token = /("(?:total_minor|spent_minor|limit_minor)"\s*:\s*)(\d+)(?=\s*[,}])|"(?:[^"\\]|\\[\s\S])*"/g;
  return JSON.parse(raw.replace(token, (match, key, digits) => key ? key + '"' + digits + '"' : match));
}

function reportMoney_(minor) {
  if (typeof minor !== 'string' || !/^\d+$/.test(minor) || exceedsInt64_(minor)) throw invalidResponse_();
  if (minor.length <= 15) return Number(minor) / 100;
  const digits = minor.padStart(3, '0');
  // Preserve kopecks in Sheets, whose numeric cells have 15 significant digits.
  return "'" + digits.slice(0, -2) + '.' + digits.slice(-2);
}

function rublesToMinor_(value) {
  const parts = /^(\d+)(?:[,.](\d{1,2}))?$/.exec(String(value).trim());
  if (!parts) throw new Error('Укажите положительную сумму в рублях с точностью до двух знаков.');
  const digits = (parts[1] + (parts[2] || '').padEnd(2, '0')).replace(/^0+(?=\d)/, '');
  if (digits === '0' || exceedsInt64_(digits)) throw new Error('Сумма вне допустимого диапазона.');
  if (typeof value === 'number' && digits.replace(/0+$/, '').length > 15) {
    throw new Error('Для точной записи большой суммы используйте текстовый формат ячейки.');
  }
  return digits;
}

function exceedsInt64_(digits) {
  return digits.length > MAX_MINOR.length || (digits.length === MAX_MINOR.length && digits > MAX_MINOR);
}

function calendarDate_(value, timeZone) {
  if (value instanceof Date && Number.isFinite(value.getTime())) {
    value = Utilities.formatDate(value, timeZone, 'yyyy-MM-dd');
  }
  if (typeof value === 'string' && /^\d{4}-\d{2}-\d{2}$/.test(value) && !value.startsWith('0000-')) {
    const date = new Date(value + 'T00:00:00Z');
    if (Number.isFinite(date.getTime()) && date.toISOString().slice(0, 10) === value) return value;
  }
  throw new Error('Укажите календарную дату в формате ГГГГ-ММ-ДД.');
}

function category_(value) {
  const category = typeof value === 'string' ? value.trim() : '';
  if (!category || [...category].length > 100 || category.includes('\0')) {
    throw new Error('Категория: текст от 1 до 100 символов.');
  }
  return category;
}

function prepareSheet_(book, name, row, headers) {
  const sheet = book.getSheetByName(name) || book.insertSheet(name);
  if (sheet.getLastRow() === 0) sheet.getRange(row, 1, 1, headers.length).setValues([headers]);
  return requireSheet_(book, name, row, headers);
}

function requireSheet_(book, name, row, headers) {
  const sheet = book.getSheetByName(name);
  const actual = sheet?.getRange(row, 1, 1, headers.length).getValues()[0];
  if (!actual || !headers.every((header, index) => header === actual[index])) {
    throw new Error(`Проверьте структуру листа ${name} и выполните «Подготовить листы» для пустых листов.`);
  }
  return sheet;
}

function normalizeUrl_(value) {
  const match = /^https:\/\/((?:[a-z\d](?:[a-z\d-]*[a-z\d])?\.)+[a-z][a-z\d-]*)(?::([1-9]\d{0,4}))?\/?$/i
    .exec(value.trim());
  if (!match || Number(match[2]) > 65535) {
    throw new Error('Введите публичный HTTPS-адрес Gateway без пути, параметров и учётных данных.');
  }
  return 'https://' + match[1].toLowerCase() + (match[2] ? ':' + match[2] : '');
}

function apiUrl_() {
  const value = userProperties_().getProperty(API_URL);
  if (!value) throw new Error('Сначала настройте HTTPS API.');
  return normalizeUrl_(value);
}

function apiToken_() {
  const token = userProperties_().getProperty(API_TOKEN);
  if (!token) throw loginRequired_('Войдите через меню «Личные расходы».');
  return token;
}

function loginRequired_(message) {
  return Object.assign(new Error(message), { loginRequired: true });
}

function invalidResponse_() {
  return Object.assign(new Error('Ответ API не соответствует ожидаемому формату.'), { uncertain: true });
}

function userProperties_() {
  return PropertiesService.getUserProperties();
}

function withUserLock_(action) {
  const lock = LockService.getUserLock();
  if (!lock.tryLock(2000)) throw new Error('Другая операция ещё выполняется. Проверьте строки и повторите через меню.');
  try {
    return action();
  } finally {
    try {
      SpreadsheetApp.flush();
    } finally {
      lock.releaseLock();
    }
  }
}

function requireOwner_(book) {
  const owner = book.getOwner()?.getEmail();
  if (!owner || owner !== Session.getEffectiveUser().getEmail()) {
    throw new Error('Эта команда доступна владельцу личной таблицы.');
  }
  return owner;
}

function requirePersonalSheet_(book) {
  const owner = requireOwner_(book);
  if (book.getEditors().some((editor) => editor.getEmail() !== owner)) {
    throw new Error('Для автоматической отправки оставьте право редактирования только владельцу.');
  }
  return owner;
}

function runMenu_(action) {
  const book = SpreadsheetApp.getActiveSpreadsheet();
  try {
    requireOwner_(book);
    const message = action(book);
    if (message) book.toast(message, 'Личные расходы', 8);
  } catch (error) {
    book.toast(error.message, 'Личные расходы', 8);
  }
}

function prompt_(message) {
  const ui = SpreadsheetApp.getUi();
  const response = ui.prompt(message, ui.ButtonSet.OK_CANCEL);
  return response.getSelectedButton() === ui.Button.OK ? response.getResponseText() : null;
}
