/**
 * Система аналитики личных трат: Google Таблица как интерфейс к HTTP API (Gateway).
 *
 * Скрипт привязан к таблице (Расширения -> Apps Script). Шаблон таблицы: листы
 * «Настройки», «Транзакции», «Бюджеты», «Отчёт» (лист «Экспорт» создаётся сам).
 *
 * Токен доступа хранится в UserProperties (виден только владельцу скрипта), пароль нигде не сохраняется.
 * Адрес API берётся из ячейки «Настройки!B1».
 */

var SHEET_SETTINGS = 'Настройки';
var SHEET_TX = 'Транзакции';
var SHEET_BUDGETS = 'Бюджеты';
var SHEET_REPORT = 'Отчёт';
var SHEET_EXPORT = 'Экспорт';

var PROP_TOKEN = 'ACCESS_TOKEN';
var PROP_EXPIRES = 'ACCESS_TOKEN_EXPIRES_AT';

// Столбцы листа «Транзакции»: A дата, B категория, C сумма, D описание, E статус.
var TX_COL = { DATE: 1, CATEGORY: 2, AMOUNT: 3, DESCRIPTION: 4, STATUS: 5 };
// Столбцы листа «Бюджеты»: A категория, B лимит, C статус.
var BUDGET_COL = { CATEGORY: 1, LIMIT: 2, STATUS: 3 };

var STATUS_SENT = 'Отправлено';
var STATUS_ERROR = 'Ошибка';

// ---------------------------------------------------------------------------
// Меню
// ---------------------------------------------------------------------------

function onOpen() {
  SpreadsheetApp.getUi()
    .createMenu('Траты')
    .addItem('Войти', 'login')
    .addItem('Зарегистрироваться', 'register')
    .addSeparator()
    .addItem('Отправить новые транзакции', 'sendTransactions')
    .addItem('Отправить новые транзакции одним CSV-импортом', 'importTransactionsCsv')
    .addItem('Сохранить бюджеты', 'saveBudgets')
    .addSeparator()
    .addItem('Загрузить отчёт за период', 'loadReport')
    .addItem('Выгрузить транзакции (CSV) на лист «Экспорт»', 'exportCsv')
    .addToUi();
}

// ---------------------------------------------------------------------------
// Авторизация
// ---------------------------------------------------------------------------

function login() {
  guard_(function () { authenticate_('/api/auth/login', 'Вход'); });
}

function register() {
  guard_(function () { authenticate_('/api/auth/register', 'Регистрация'); });
}

function authenticate_(path, title) {
  var ui = SpreadsheetApp.getUi();
  var settings = getSettings_();
  if (!settings.email) {
    ui.alert(title, 'Укажите email в ячейке «Настройки!B2».', ui.ButtonSet.OK);
    return;
  }
  var answer = ui.prompt(title, 'Пароль для ' + settings.email + ' (не короче 8 символов; нигде не сохраняется):', ui.ButtonSet.OK_CANCEL);
  if (answer.getSelectedButton() !== ui.Button.OK) {
    return;
  }
  var res = apiRequest_('POST', path, { email: settings.email, password: answer.getResponseText() }, { auth: false });
  if (res.code !== 200 && res.code !== 201) {
    ui.alert(title, 'Не получилось: ' + errorText_(res), ui.ButtonSet.OK);
    return;
  }
  var props = PropertiesService.getUserProperties();
  props.setProperty(PROP_TOKEN, res.json.access_token);
  props.setProperty(PROP_EXPIRES, String(res.json.expires_at || ''));
  setSettingsStatus_('Вошли как ' + settings.email + ' (токен до ' + (res.json.expires_at || '?') + ')');
  ui.alert(title, 'Готово. Токен сохранён.', ui.ButtonSet.OK);
}

// ---------------------------------------------------------------------------
// Транзакции
// ---------------------------------------------------------------------------

/**
 * Отправляет по одной все строки без статуса «Отправлено». Порядок строк сохраняется,
 * поэтому проверка лимита бюджета на сервере работает так же, как при ручном вводе.
 */
function sendTransactions_() {
  var sheet = getSheet_(SHEET_TX);
  var rows = readPendingTransactions_(sheet);
  if (rows.length === 0) {
    toast_('Нет новых строк для отправки.');
    return;
  }
  var sent = 0;
  var failed = 0;
  rows.forEach(function (row) {
    var status;
    if (row.error) {
      status = STATUS_ERROR + ': ' + row.error;
      failed++;
    } else {
      var res = apiRequest_('POST', '/api/transactions', row.payload);
      if (res.code === 201) {
        status = STATUS_SENT + ' (id ' + res.json.id + ')';
        sent++;
      } else if (res.code === 409) {
        status = STATUS_ERROR + ': превышен лимит бюджета, транзакция не сохранена';
        failed++;
      } else {
        status = STATUS_ERROR + ': ' + errorText_(res);
        failed++;
      }
    }
    sheet.getRange(row.rowNumber, TX_COL.STATUS).setValue(status);
  });
  toast_('Отправлено: ' + sent + ', с ошибкой: ' + failed + '.');
}

/**
 * Отправляет все новые строки одним запросом POST /api/transactions/import (CSV).
 * Сервер сохраняет корректные строки и возвращает отчёт об ошибках по номерам строк.
 */
function importTransactionsCsv_() {
  var sheet = getSheet_(SHEET_TX);
  var rows = readPendingTransactions_(sheet);
  var valid = rows.filter(function (r) { return !r.error; });
  rows.filter(function (r) { return r.error; }).forEach(function (r) {
    sheet.getRange(r.rowNumber, TX_COL.STATUS).setValue(STATUS_ERROR + ': ' + r.error);
  });
  if (valid.length === 0) {
    toast_('Нет корректных новых строк для импорта.');
    return;
  }
  var res = apiRequest_('POST', '/api/transactions/import', null, {
    contentType: 'text/csv',
    rawBody: buildCsv_(valid)
  });
  if (res.code !== 200) {
    toast_('Импорт не выполнен: ' + errorText_(res));
    return;
  }
  // Строка 1 CSV - заголовок, поэтому строке valid[i] соответствует строка файла i + 2.
  var errorsByLine = {};
  (res.json.errors || []).forEach(function (e) { errorsByLine[e.index] = e.error; });
  valid.forEach(function (row, i) {
    var message = errorsByLine[i + 2];
    sheet.getRange(row.rowNumber, TX_COL.STATUS).setValue(message ? STATUS_ERROR + ': ' + message : STATUS_SENT + ' (импорт)');
  });
  toast_('Импорт: принято ' + res.json.accepted + ', отклонено ' + res.json.rejected + '.');
}

function readPendingTransactions_(sheet) {
  var last = sheet.getLastRow();
  if (last < 2) {
    return [];
  }
  var tz = Session.getScriptTimeZone();
  var values = sheet.getRange(2, 1, last - 1, TX_COL.STATUS).getValues();
  var pending = [];
  values.forEach(function (v, i) {
    var status = String(v[TX_COL.STATUS - 1] || '');
    var blank = v.slice(0, 4).every(function (cell) { return cell === '' || cell === null; });
    if (blank || status.indexOf(STATUS_SENT) === 0) {
      return;
    }
    var parsed = parseTransactionRow_(v, tz);
    parsed.rowNumber = i + 2;
    pending.push(parsed);
  });
  return pending;
}

/** Превращает строку листа в тело запроса. При ошибке возвращает {error}. */
function parseTransactionRow_(v, tz) {
  var date = normalizeDate_(v[TX_COL.DATE - 1], tz);
  if (!date) {
    return { error: 'неверная дата (нужна ГГГГ-ММ-ДД или ДД.ММ.ГГГГ)' };
  }
  var category = String(v[TX_COL.CATEGORY - 1] || '').trim();
  if (!category) {
    return { error: 'не указана категория' };
  }
  var amount = parseAmount_(v[TX_COL.AMOUNT - 1]);
  if (amount === null || amount === 0) {
    return { error: 'сумма должна быть числом, не равным нулю' };
  }
  return {
    payload: {
      date: date,
      category: category,
      amount: amount,
      description: String(v[TX_COL.DESCRIPTION - 1] || '').trim()
    }
  };
}

function normalizeDate_(value, tz) {
  if (Object.prototype.toString.call(value) === '[object Date]' && !isNaN(value.getTime())) {
    return Utilities.formatDate(value, tz, 'yyyy-MM-dd');
  }
  var s = String(value || '').trim();
  var iso = /^(\d{4})-(\d{2})-(\d{2})$/.exec(s);
  if (iso) {
    return s;
  }
  var ru = /^(\d{1,2})\.(\d{1,2})\.(\d{4})$/.exec(s);
  if (ru) {
    return ru[3] + '-' + ('0' + ru[2]).slice(-2) + '-' + ('0' + ru[1]).slice(-2);
  }
  return null;
}

function parseAmount_(value) {
  if (typeof value === 'number') {
    return isFinite(value) ? value : null;
  }
  var s = String(value === null || value === undefined ? '' : value).replace(/\s/g, '').replace(',', '.');
  if (s === '' || isNaN(Number(s))) {
    return null;
  }
  return Number(s);
}

function csvCell_(value) {
  var s = String(value);
  return /[",\n\r]/.test(s) ? '"' + s.replace(/"/g, '""') + '"' : s;
}

function buildCsv_(rows) {
  var lines = ['date,amount,category,description'];
  rows.forEach(function (r) {
    var p = r.payload;
    lines.push([p.date, p.amount, p.category, p.description].map(csvCell_).join(','));
  });
  return lines.join('\n') + '\n';
}

// ---------------------------------------------------------------------------
// Бюджеты
// ---------------------------------------------------------------------------

function saveBudgets_() {
  var sheet = getSheet_(SHEET_BUDGETS);
  var last = sheet.getLastRow();
  if (last < 2) {
    toast_('На листе «Бюджеты» нет строк.');
    return;
  }
  var values = sheet.getRange(2, 1, last - 1, BUDGET_COL.LIMIT).getValues();
  var ok = 0;
  var failed = 0;
  values.forEach(function (v, i) {
    var category = String(v[BUDGET_COL.CATEGORY - 1] || '').trim();
    if (!category && (v[BUDGET_COL.LIMIT - 1] === '' || v[BUDGET_COL.LIMIT - 1] === null)) {
      return;
    }
    var limit = parseAmount_(v[BUDGET_COL.LIMIT - 1]);
    var status;
    if (!category || limit === null || limit <= 0) {
      status = STATUS_ERROR + ': нужны категория и лимит больше нуля';
      failed++;
    } else {
      var res = apiRequest_('POST', '/api/budgets', { category: category, limit: limit });
      if (res.code === 201) {
        status = 'Сохранено';
        ok++;
      } else {
        status = STATUS_ERROR + ': ' + errorText_(res);
        failed++;
      }
    }
    sheet.getRange(i + 2, BUDGET_COL.STATUS).setValue(status);
  });
  toast_('Бюджеты: сохранено ' + ok + ', с ошибкой ' + failed + '.');
}

// ---------------------------------------------------------------------------
// Отчёт и экспорт
// ---------------------------------------------------------------------------

/** Загружает отчёт за период «Настройки!B3:B4» на лист «Отчёт». */
function loadReport_() {
  var settings = getSettings_();
  var tz = Session.getScriptTimeZone();
  var from = normalizeDate_(settings.from, tz);
  var to = normalizeDate_(settings.to, tz);
  if (!from || !to) {
    SpreadsheetApp.getUi().alert('Укажите период в ячейках «Настройки!B3» и «Настройки!B4» (ГГГГ-ММ-ДД).');
    return;
  }
  var res = apiRequest_('GET', '/api/reports/summary?from=' + encodeURIComponent(from) + '&to=' + encodeURIComponent(to));
  if (res.code !== 200) {
    toast_('Отчёт не загружен: ' + errorText_(res));
    return;
  }
  var data = reportToRows_(res.json);
  var sheet = getSheet_(SHEET_REPORT);
  sheet.clearContents();
  sheet.clearFormats();
  sheet.getRange(1, 1, data.rows.length, 5).setValues(data.rows);
  sheet.getRange(1, 1, 1, 5).setFontWeight('bold');
  sheet.getRange(2, 5, Math.max(data.categoryCount, 1), 1).setNumberFormat('0.0%');
  // Подсветка использования бюджета: >= 100% красным, >= 80% жёлтым.
  for (var i = 0; i < data.categoryCount; i++) {
    var pct = data.rows[i + 1][4];
    if (pct !== '') {
      sheet.getRange(i + 2, 5).setBackground(pct >= 1 ? '#f4c7c3' : pct >= 0.8 ? '#fce8b2' : '#b7e1cd');
    }
  }
  var summaryRow = data.categoryCount + 3;
  sheet.getRange(summaryRow, 1, 3, 2).setValues(data.summary);
  sheet.getRange(summaryRow, 1, 3, 1).setFontWeight('bold');
  sheet.setFrozenRows(1);
  toast_('Отчёт за ' + from + ' - ' + to + ' загружен.');
}

/** Чистая функция: ответ API -> строки таблицы. Покрыта тестом в node. */
function reportToRows_(report) {
  var rows = [['Категория', 'Итого', 'Расходы', 'Лимит бюджета', 'Выполнение бюджета']];
  var categories = report.categories || [];
  categories.forEach(function (c) {
    var hasLimit = c.budget_limit !== undefined && c.budget_limit !== null;
    rows.push([
      c.category,
      c.total,
      c.expenses || 0,
      hasLimit ? c.budget_limit : '',
      hasLimit && c.budget_used_percent !== undefined ? Math.round(c.budget_used_percent * 100) / 10000 : ''
    ]);
  });
  return {
    rows: rows,
    categoryCount: categories.length,
    summary: [
      ['Доходы за период', report.income || 0],
      ['Расходы за период', report.expenses || 0],
      ['Баланс', report.balance || 0]
    ]
  };
}

function exportCsv_() {
  var settings = getSettings_();
  var tz = Session.getScriptTimeZone();
  var path = '/api/transactions/export.csv';
  var from = normalizeDate_(settings.from, tz);
  var to = normalizeDate_(settings.to, tz);
  if (from && to) {
    path += '?from=' + encodeURIComponent(from) + '&to=' + encodeURIComponent(to);
  }
  var res = apiRequest_('GET', path);
  if (res.code !== 200) {
    toast_('Экспорт не выполнен: ' + errorText_(res));
    return;
  }
  var table = Utilities.parseCsv(res.text);
  var sheet = getSheet_(SHEET_EXPORT, true);
  sheet.clearContents();
  if (table.length > 0) {
    sheet.getRange(1, 1, table.length, table[0].length).setValues(table);
    sheet.getRange(1, 1, 1, table[0].length).setFontWeight('bold');
  }
  toast_('Выгружено строк: ' + Math.max(table.length - 1, 0) + '.');
}

function sendTransactions() {
  return guard_(sendTransactions_);
}

function importTransactionsCsv() {
  return guard_(importTransactionsCsv_);
}

function saveBudgets() {
  return guard_(saveBudgets_);
}

function loadReport() {
  return guard_(loadReport_);
}

function exportCsv() {
  return guard_(exportCsv_);
}

// ---------------------------------------------------------------------------
// HTTP и вспомогательные функции
// ---------------------------------------------------------------------------

/**
 * options.auth = false: без заголовка Authorization (вход и регистрация).
 * options.rawBody + options.contentType: отправить текст как есть (CSV).
 * Возвращает {code, text, json}. При 401 удаляет сохранённый токен.
 */
function apiRequest_(method, path, payload, options) {
  options = options || {};
  var settings = getSettings_();
  var baseUrl = String(settings.baseUrl || '').trim().replace(/\/+$/, '');
  if (!baseUrl) {
    throw new Error('Укажите адрес API в ячейке «Настройки!B1», например https://api.example.com');
  }
  var params = { method: method.toLowerCase(), muteHttpExceptions: true, headers: {} };
  if (options.auth !== false) {
    var token = PropertiesService.getUserProperties().getProperty(PROP_TOKEN);
    if (!token) {
      throw new Error('Нет токена: выберите меню «Траты -> Войти».');
    }
    params.headers.Authorization = 'Bearer ' + token;
  }
  if (options.rawBody !== undefined) {
    params.contentType = options.contentType || 'text/plain';
    params.payload = options.rawBody;
  } else if (payload !== undefined && payload !== null) {
    params.contentType = 'application/json';
    params.payload = JSON.stringify(payload);
  }
  var response = UrlFetchApp.fetch(baseUrl + path, params);
  var code = response.getResponseCode();
  var text = response.getContentText();
  var json = null;
  try {
    json = JSON.parse(text);
  } catch (e) {
    json = null;
  }
  if (code === 401 && options.auth !== false) {
    PropertiesService.getUserProperties().deleteProperty(PROP_TOKEN);
    throw new Error('Токен недействителен или истёк: выберите меню «Траты -> Войти».');
  }
  return { code: code, text: text, json: json };
}

/** Показывает понятное сообщение вместо «Exception: ...» (нет токена, не задан адрес и т. п.). */
function guard_(fn) {
  try {
    return fn();
  } catch (e) {
    var ui = SpreadsheetApp.getUi();
    ui.alert('Траты', String(e && e.message ? e.message : e), ui.ButtonSet.OK);
    return null;
  }
}

function errorText_(res) {
  if (res.json && res.json.error) {
    return res.json.error + ' (HTTP ' + res.code + ')';
  }
  return 'HTTP ' + res.code;
}

function getSettings_() {
  var sheet = getSheet_(SHEET_SETTINGS);
  var v = sheet.getRange(1, 2, 4, 1).getValues();
  return { baseUrl: v[0][0], email: String(v[1][0] || '').trim(), from: v[2][0], to: v[3][0] };
}

function setSettingsStatus_(text) {
  getSheet_(SHEET_SETTINGS).getRange(5, 2).setValue(text);
}

function getSheet_(name, create) {
  var ss = SpreadsheetApp.getActiveSpreadsheet();
  var sheet = ss.getSheetByName(name);
  if (!sheet && create) {
    sheet = ss.insertSheet(name);
  }
  if (!sheet) {
    throw new Error('Нет листа «' + name + '». Используйте шаблон таблицы из репозитория.');
  }
  return sheet;
}

function toast_(text) {
  SpreadsheetApp.getActiveSpreadsheet().toast(text, 'Траты', 8);
}

// Для тестов в node; в Apps Script `module` не определён, и блок пропускается.
if (typeof module !== 'undefined' && module.exports) {
  module.exports = {
    normalizeDate_: normalizeDate_, parseAmount_: parseAmount_, parseTransactionRow_: parseTransactionRow_,
    buildCsv_: buildCsv_, reportToRows_: reportToRows_, apiRequest_: apiRequest_,
    login: login, register: register, sendTransactions: sendTransactions, importTransactionsCsv: importTransactionsCsv,
    saveBudgets: saveBudgets, loadReport: loadReport, exportCsv: exportCsv
  };
}
