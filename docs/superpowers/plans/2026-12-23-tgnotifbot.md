# TgNotifBot — план имплементации

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Telegram-бот на Go: будильник-цикл до пар (rasp.dmami.ru), диф изменений расписания, тест-уведомление, деплой под systemd.

**Architecture:** один процесс: long-polling tgbotapi + тик-луп тревог (30 с) + поллер дифа (метки 09:00/20:00/22:00/23:00 МСК) + SQLite (single file, WAL), тонкий in-memory поверх БД.

**Tech Stack:** Go ≥ 1.22, `github.com/go-telegram-bot-api/telegram-bot-api/v5`, `modernc.org/sqlite` (pure Go, без CGO), stdlib `net/http`, `slog`.

**Spec:** `docs/superpowers/specs/2026-12-23-tgnotifbot-design.md` — исполняющие агенты читают спеку и план вместе; в спорном случае спека главная.

## Global Constraints (из спеки §3, §9, §10)

- Часовой пояс — `Europe/Moscow`; в коде `time.LoadLocation("Europe/Moscow")`, бинарник импортирует `_ "time/tzdata"`. Все времена пар/меток — только в этой зоне.
- HTTP к dmami: `Referer: https://rasp.dmami.ru/` (константа), браузерный `User-Agent`, таймаут 10 с, до 3 попыток с бэкоффом 1 с / 2 с.
- Массив меток дифа (МСК): `09:00, 20:00, 22:00, 23:00` — ровно 4 раза в сутки.
- Тик тревог: 30 с, выравнивание к границам минут (`:00`/`:30`).
- Значения `offset_min`: только `60 | 10 | 5`. `mode`: `first | all`. Задержки теста: `60 | 120 | 300` с; дедлайн тест-цикла = старт + 3 мин.
- Тексты сообщений — дословно как в спеке §6/§7 (см. соответствующие задачи), по-русски.
- Times в SQLite: TEXT, формат RFC3339 в UTC; назад — `time.Parse(time.RFC3339, …)`.
- `BOT_TOKEN` обязателен (без него `exit(1)` с сообщением в stderr); `NOTIF_DB` default `./tgnotifbot.db`; `NOTIF_LOG_LEVEL` default `info`.
- CGO запрещён (кросс-компиляция `CGO_ENABLED=0`).
- Golden-фикстуры уже в репо: `internal/schedule/testdata/semester.json`, `testdata/session.json`.

## Review Focus

1. **Форма API изменилась/ключ пропал** (grid nil, пустые слоты, новое поле) — Parse обязан пережить это без паники: отсутствие → «пар нет». Тест в Task 2 (шаг с мутацией fixture).
2. **Цикл переходит полночь** (пара 19:30, дедлайн 21:00) — дедлайн по абсолютному времени, тик не сбрасывается сменой даты. Тест в Task 7.
3. **Кнопку ack жмёт не владелец** (другой chat_id в групповом чате) — callback обязан игнорировать чужой ack. Тест в Task 11.
4. **Кэш старше 12 ч к моменту алерта** — в текст добавляется ` ⚠ данные от HH:MM` (МСК). Тест в Task 8.
5. **Два юзера одной группы** — диф-сообщение приходит каждому ровно один раз. Тест в Task 10.

---

### Task 1: каркас модуля, config, clock, схема БД

**Files:**
- Create: `go.mod`, `.gitignore` (`/tgnotifbot`, `*.db`, `.env`), `.env.example`
- Create: `internal/config/config.go`, `internal/clock/clock.go`
- Create: `internal/store/store.go`, `internal/store/migrate.go`
- Test: `internal/config/config_test.go`, `internal/store/store_test.go`

**Interfaces (Produces):**
- `type Clock interface { Now() time.Time }`; `clock.RealClock{}` — реализация.
- `config.Load() (Config, error)`; `type Config struct { Token, DBPath, LogLevel string }`.
- `store.Open(path string) (*Store, error)` — WAL + миграции (таблицы из спеки §5: `users`, `alarms`, `schedule_cache`, `diff_state`, `dialog_state`); `(*Store).Close() error`.

- [ ] **Step 1: failing test config** — `config_test.go`: без `BOT_TOKEN` → `Load()` возвращает ошибку; с `BOT_TOKEN=t`, `NOTIF_DB=/tmp/x.db` → `Config{Token:"t", DBPath:"/tmp/x.db", LogLevel:"info"}`; с `NOTIF_LOG_LEVEL=debug` → `LogLevel:"debug"`.
- [ ] **Step 2: run** `go test ./internal/config/ -v` → FAIL (не определено).
- [ ] **Step 3: implement** `config.Load()` через `os.LookupEnv`; значения по умолчанию как в Global Constraints.
- [ ] **Step 4: run** → PASS.
- [ ] **Step 5: failing test store** — `store_test.go`: `Open(t.TempDir()+"/t.db")`; проверка `PRAGMA journal_mode` = `wal`; запрос к `sqlite_master` находит все 5 таблиц; повторный `Open` (миграции идемпотентны) не ошибка.
- [ ] **Step 6: run** → FAIL.
- [ ] **Step 7: implement** `store.Open`: `database/sql` + `modernc.org/sqlite`; `migrate.go` — embedded `[]string` DDL, идемпотентный (`CREATE TABLE IF NOT EXISTS`). Колонки — точно по спеке §5, включая `alarms.test` (INTEGER NOT NULL DEFAULT 0) и `dialog_state.step/tmp`.
- [ ] **Step 8: run** `go test ./internal/... -v` → PASS. **Step 9: commit** `feat: scaffold, config, clock, sqlite schema`.

### Task 2: типы dmami + таблицы звонков + tolerant Parse

**Files:**
- Create: `internal/schedule/types.go`, `internal/schedule/bells.go`, `internal/schedule/parse.go`
- Test: `internal/schedule/parse_test.go`, `internal/schedule/bells_test.go`
- Fixtures (уже закоммичены): `internal/schedule/testdata/{semester,session}.json`

**Interfaces (Produces):**
- `type Auditory struct { Title, Color string }`
- `type Lesson struct { Dts, Df, Dt, Sbj, Teacher string; Teachers []string; Auditories []Auditory; ShortRooms []string; Location, Type string; ELink *string }` — json-теги точно как в API (`dts,df,dt,sbj,teacher,teachers,auditories,shortRooms,location,type,e_link`).
- `type GroupInfo struct { Title string; Course int; DateFrom, DateTo string; Evening int; Comment *string }` (`title,course,dateFrom,dateTo,evening,comment`).
- `type Response struct { Status string; Grid map[string]map[string][]Lesson; Group GroupInfo; IsSession bool }` (`status,grid,group,isSession`).
- `type Schedule struct { Sem, Ses Response }`
- `Parse(group string, semRaw, sesRaw []byte) (*Schedule, error)` — nil/пустые/битые части не вызывают панику и не дают ошибку (grid = пустая карта); ошибку — только если оба payload невалидный JSON.
- `type SlotTime struct { Start, End time.Time }`; `Bell(evening, slot int, day time.Time) (SlotTime, bool)` — `day`/результат в МСК; таблицы — дословно из спеки §3 (3 варианта × 7 пар); `slot` вне 1..7 → `false`.

- [ ] **Step 1: failing test bells** — `bells_test.go` (таблица ожиданий из спеки §3):
  - `Bell(0, 1, d)` = `9:00–10:30`, `Bell(0,7,d)` = `19:30–21:00`;
  - `Bell(1,6,d)` = `18:20–19:40`, `Bell(1,7,d)` = `19:50–21:10`;
  - `Bell(2,6,d)` = `18:30–20:00`, `Bell(2,7,d)` = `20:10–21:40`;
  - `Bell(0,6,d).Start` == `Bell(1,6,d).Start` (пары 1–5 одинаковы во всех трёх);
  - `Bell(0,8,d)` → `false`, `Bell(3,1,d)` → `false`;
  - `Start.Equal(t)` где `t` — то же время в `time.FixedZone("MSK", 3*3600)` (часовая зона именно MSK).
- [ ] **Step 2: run** → FAIL. **Step 3: implement** `bells.go` — `map[int]map[int][2]string` + `time.ParseInRow...` (парс `"9:00"`/`"10:30"` и сшивание с датой `day` в МСК).
- [ ] **Step 4: run** → PASS.
- [ ] **Step 5: failing test parse** — `parse_test.go`:
  - `Parse("241-337", fixture semester, fixture session)`: `Ses.Group.Title=="241-337"`, `Ses.IsSession`, `Ses.Grid["2027-01-11"]["3"][0].Sbj=="Проектная деятельность"`, `Sem.Grid["1"]["3"][0].Type=="Практика"`, `Sem.Group.Evening==0`;
  - `Parse("g", []byte("not json"), []byte("not json"))` → ошибка;
  - `Parse("g", []byte(`{"status":"ok"}`), []byte(`{"status":"ok"}`))` → ok, `Grid` непустая карта;
  - Review Focus №1: тот же fixture `semester.json`, в котором программно удалили поле `grid` → `Sem.Grid` пустая, ошибки нет, паники нет.
- [ ] **Step 6: run** → FAIL. **Step 7: implement** `parse.go` (json.Unmarshal + защита nil-карт).
- [ ] **Step 8: run** → PASS. **Step 9: commit** `feat: dmami types, bell tables, tolerant parser`.

### Task 3: HTTP-клиент dmami (Referer/UA/retry)

**Files:**
- Create: `internal/schedule/client.go`
- Test: `internal/schedule/client_test.go`

**Interfaces:**
- Consumes: ничего (транспорт чистый).
- Produces: `type Client struct { BaseURL string; HTTP *http.Client }`; `NewClient() *Client` (BaseURL `https://rasp.dmami.ru`, HTTP с таймаутом 10 с); `(*Client).Fetch(ctx context.Context, group string) (semRaw, sesRaw []byte, err error)` — 2 GET `/site/group?group=X&session=0|1`; каждые обе просьбы с retries: 3 попытки, паузы 1 с / 2 с; ошибка — если и третий раз не ок. Referer/UA обязательны на каждом запросе.
- Проверка заголовков и retry — через `httptest.Server`.

- [ ] **Step 1: failing test** — `client_test.go`:
  - сервер проверяет: `Referer == "https://rasp.dmami.ru/"`, `User-Agent` непуст и содержит `Mozilla`, URL-параметры `group`/`session`; отвечает `{"status":"ok","grid":{},"group":{"title":"241-337"},"isSession":true}`;
  - `Fetch(ctx,"241-337")` → оба payload распарсятся `Parse`-ом без ошибки; сделано ровно 2 запроса (session=0 и session=1);
  - retry: счётчик неудач — первые 2 ответа `500` на session=0, потом 200 → итого 3 запроса session=0, без ошибки;
  - упорный 500 (все 3 попытки обеих сессий) → ошибка.
  - Использовать `t.Setenv` нельзя (тайминги через контекст теста), между attempt не спать в тесте дольше 3 с: подменить `Client.HTTP`/бэкофф полями структуры (backoff base — поле, в тесте = 1 мс).
- [ ] **Step 2: run** → FAIL. **Step 3: implement** (небольшая обёртка `doWithRetry(ctx, url) ([]byte, error)`).
- [ ] **Step 4: run** → PASS. **Step 5: commit** `feat: dmami http client with referer and retry`.

### Task 4: разрешение «пары сегодня/завтра» + валидация группы + рендер

**Files:**
- Create: `internal/schedule/resolve.go`, `internal/schedule/render.go`
- Test: `internal/schedule/resolve_test.go`, `internal/schedule/render_test.go`

**Interfaces:**
- Consumes: `Schedule`, `Bell`, `Parse` (Task 2).
- Produces:
  - `type DayLesson struct { Date time.Time; Slot int; Start, End time.Time; Lesson Lesson }`
  - `(*Schedule).LessonsOn(date time.Time) []DayLesson` — `date` любой tz, внутри приводится к МСК; правило спеки §3: сессия если `Ses.IsSession && Ses.Group.DateFrom ≤ y ≤ Ses.Group.DateTo` (grid по `YYYY-MM-DD`), иначе семестр: строка weekday `1..6` (вс — пусто), фильтр `Lesson.Df ≤ y ≤ Lesson.Dt` (строгий ISO-парсинг, битые даты — урок пропускается); пустые слоты (`len==0`) пропускаются; результат сортировка по `Slot`, `Start/End` из `Bell(Sem.Group.Evening или Ses.Group.Evening, …)` — evening берётся из того ответа, чья сетка применилась;
  - `(*Schedule).Valid() bool` — `Status=="ok" && Group.Title!=""` (обе части);
  - `RenderDay(title string, d time.Time, ls []DayLesson) string` — заголовок `📅 Расписание {титул} — {пн, 2 янв 2006}`, далее по строке на пару `HH:MM–HH:MM   пара {N}   {sbj}   {location} ({type})`; пусто → `Пар нет 🌴`.

- [ ] **Step 1: failing test resolve** — `resolve_test.go` (фикстуры Task 2):
  - `LessonsOn(2027-01-11 MSK)` → берёт сессию; содержит slot 3 с `Sbj=="Проектная деятельность"`, `Start` `12:20` МСК, `Slot==3`;
  - `LessonsOn(2026-12-18 MSK)` (пятница в семестре) → берёт семестр, только уроки с `df≤d≤dt`;
  - `LessonsOn(2026-12-25 MSK)` — пусто (`[]`, не nil-panic);
  - дата за пределами обоих периодов (2026-07-15) → пусто;
  - сессия с `DateFrom>dateTo` (инвертированная, мутация fixture) → безопасно пусто;
  - `Schedule.Valid()` на фиксстурах true; на `{"status":"err"}` false.
- [ ] **Step 2: run** → FAIL. **Step 3: implement** `resolve.go`.
- [ ] **Step 4: run** → PASS.
- [ ] **Step 5: failing test render** — `render_test.go`: содержит `12:20–13:50`, `пара 3`, `«Проектная деятельность»` → нет, формат строки выше фиксирован; `Пар нет 🌴` для пустого; заголовок с датой `11 янв 2027`.
- [ ] **Step 6: run** → PASS. **Step 7: run all** `go test ./...` → PASS. **Step 8: commit** `feat: today resolution, group validation, day renderer`.

### Task 5: репозитории store (users/alarms/dialog/cache/diff_state)

**Files:**
- Create: `internal/store/models.go`, `internal/store/users.go`, `internal/store/alarms.go`, `internal/store/dialog.go`, `internal/store/cache.go`
- Test: `internal/store/repos_test.go`

**Interfaces:**
- Consumes: `store.Open` (Task 1).
- Produces (все на `*Store`):
  - `type User struct { ChatID int64; GroupCode string; OffsetMin int; Mode string; DiffEnabled bool; CreatedAt time.Time }`
  - `UpsertUser(u User) error` (INSERT OR REPLACE); `UserByChatID(chatID int64) (User, bool, error)`; `AllUsers() ([]User, error)`; `UsersOfGroup(group string) ([]User, error)` — только `diff_enabled=1`;
  - `type Alarm struct { ChatID int64; DayDate time.Time; Slot int; NextFireAt, Deadline time.Time; AckToken string; Test bool }`
  - `SaveAlarm(a Alarm) error` (upsert по chat_id), `DeleteAlarm(chatID int64) error`, `AlarmByChat(chatID int64) (Alarm, bool, error)`, `Alarms() ([]Alarm, error)` — упорядочить по `NextFireAt`; сериализация времени — RFC3339 UTC (см. Task 1 constraint);
  - `SetDialog(chatID int64, step, tmp string) error`, `DialogByChat(chatID int64) (step, tmp string, ok bool, err error)`, `DeleteDialog(chatID int64) error`;
  - `SaveScheduleCache(group, semRaw, sesRaw []byte, fetchedAt time.Time) error`; `ScheduleCache(group string) (semRaw, sesRaw []byte, fetchedAt time.Time, ok bool, err error)`;
  - `SaveSnapshot(group, canon string, at time.Time) error`; `Snapshot(group string) (string, time.Time, bool, error)`.

- [ ] **Step 1: failing test** — `repos_test.go` (roundtrip на temp-БД): upsert юзера → чтение все поля побитно; второй upsert заменяет; `UsersOfGroup` не возвращает `diff_enabled=false`; SaveAlarm→AlarmByChat (test=1 сохраняется); DeleteAlarm → ok=false; `Alarms()` возвращает 2 записи по порядку `NextFireAt`; dialog set→get→delete; cache save→get побайтово равные payload; snapshot→get.
- [ ] **Step 2: run** → FAIL. **Step 3: implement.**
- [ ] **Step 4: run** `go test ./internal/store/` → PASS. **Step 5: commit** `feat: sqlite repositories`.

### Task 6: schedule.Cache — кэш по требованию (>1 ч для будильников)

**Files:**
- Create: `internal/schedule/cache.go`
- Test: `internal/schedule/cache_test.go`

**Interfaces:**
- Consumes: `Client.Fetch`/`Parse`, `store.SaveScheduleCache/ScheduleCache`.
- Produces: `type Fetcher interface { Fetch(ctx context.Context, group string) (semRaw, sesRaw []byte, err error) }` (реализует `*Client`); `type Cache struct { … }; NewCache(cli Fetcher, st *store.Store, cl clock.Clock) *Cache`;
  - `(*Cache).Get(ctx, group string) (*Schedule, time.Time, error)` — in-memory попадание: без fetch; в БД кэш свежее 1 ч: без fetch; иначе fetch → сохранить в БД → обновить память; возвращает распарсенный `Schedule` и время последнего фетча (`fetchedAt`);
  - `(*Cache).Age(group string) time.Duration` (0 если нет).
  - Mutex + `map[string]*memEntry{sched *Schedule; fetchedAt time.Time}`.

- [ ] **Step 1: failing test** — `cache_test.go` (fake Fetcher со счётчиком вызовов, temp store, fake clock):
  - первое `Get` → 1 вызов фетчера; второе `Get` сразу → вызовов всё ещё 1;
  - часы +2 ч → `Get` → вызовов 2 (БД-кэш старше 1 ч);
  - часы +30 мин → `Get` → вызовов 2 (in-memory не зависит от 1 ч — она уже новая);
  - fetcher вернул ошибку → возвращается БД-кэш + `fetchedAt` из него, ошибки нет (спека §9: деградация), `Age` отражает старое время;
  - фетчер падает и в БД пусто → ошибка наружу.
- [ ] **Step 2: run** → FAIL. **Step 3: implement.**
- [ ] **Step 4: run** → PASS. **Step 5: commit** `feat: on-demand schedule cache`.

### Task 7: alarm engine — чистая логика циклов

**Files:**
- Create: `internal/alarm/targets.go`, `internal/alarm/engine.go`
- Test: `internal/alarm/engine_test.go`

**Interfaces:**
- Consumes: `schedule.Schedule/LessonsOn/DayLesson`, `store.User/Alarm/SaveAlarm/DeleteAlarm/AlarmByChat`.
- Produces:
  - `type Sender interface { SendAlarm(chatID int64, text, ackToken, ackLabel string) error }` — реализация в Task 11;
  - `type Engine struct { St *store.Store; Send Sender; Cl clock.Clock }`
  - `FirstTarget(ls []schedule.DayLesson) (schedule.DayLesson, bool)` — минимум по `Start`, при равенстве меньший `Slot`;
  - `CycleText(first bool, g string, dl schedule.DayLesson, offsetMin int, now time.Time) string` — дословно `🔔 {группа}: {день}, пара {N} в {HH:MM} — «{sbj}», {location}. До начала {M} мин.` (день = `2 янв 2006`, M = остаток минут до `Start`, ≥0);
  - `TestText(remaining time.Duration) string` — `🧪 Тест TgNotifBot: уведомления доходят, кнопка работает. Осталось {M} мин` (после первого срабатывания M — минуты до дедлайна);
  - `(*Engine).TickUser(ctx, u store.User, sched *schedule.Schedule, stale bool, staleFrom time.Time, now time.Time) error` — полный шаг машины спеки §6:
    1. цели: `mode=="first"` → `FirstTarget` сегодня; `mode=="all"` → все сегодня с `Start ≥ now`;
    2. если активного цикла нет и для какой-то цели `now ≥ Start − offset`: создать цикл (`SaveAlarm`) — первая отправка немедленно в этом же вызове, дедлайн = `End` цели, затем `NextFireAt = now + 60 с`; label от режима/теста (`Я проснулся 🙌` / `Ок 👌`);
    3. активный цикл: если `now ≥ Deadline` → `DeleteAlarm`, ничего не слать; иначе если `now ≥ NextFireAt` → послать текст (если цикл `test` — `TestText(Deadline.Sub(now))`, иначе `CycleText`), `NextFireAt = now + 60 с`, save;
    4. если `stale` (кэш >12 ч) — к тексту боевого сообщения добавить ` ⚠ данные от {HH:MM} МСК`;
    5. сработавший цикл — ровно одна отправка за вызов;
  - `(*Engine).StartTestCycle(u store.User, delay time.Duration, now time.Time) error` — если `AlarmByChat` есть → `error`; иначе SaveAlarm{Test:1, NextFireAt:now+delay, Deadline:now+delay+3 мин, DayDate:zero, Slot:0, AckToken:"t-"+chatID}; (отправку делает тик — текст `TestText`);
  - окно `Start − offset` — только `≥`; окно пропущено целиком (`now > End`) → цикл не создаётся задним числом;

- [ ] **Step 1: failing test** — `engine_test.go` (fake Sender collects сообщений, fake clock, store temp):
  - окно: offset 10, старт 12:20 → `now=12:05` ничего, `12:10` → 1 сообщение «До начала 10 мин» с label `Я проснулся 🙌`;
  - цикл: `now=12:10` (создан), следующий tick `12:10:29` → ничего (0), `12:10:30` → сообщение, `12:11:30` → сообщение; `AlarmByChat.NextFireAt` двигается;
  - ack-поведение: после `DeleteAlarm` тик не шлёт (нажатие кнопки — Task 11, здесь чисто удаление);
  - deadline: дедлайн 13:50, tick `13:50` → удаление, 0 сообщений;
  - mode=first: первая по старту пара дня (3 дня с двумя парами, окно пересечения);
  - mode=all: каждая пара получит свой цикл (после завершения первого — окно второй: Review Focus спеки «стартует после освобождения»);
  - задним числом: окно пропущено (now > End) → 0 сообщений;
  - **полночь** (Review Focus №2): пара 19:30–21:00, тест clock через полночь до 00:01 — тик не падает, дедлайн в вчерашний день сравнивается по абсолюту;
  - test-цикл: `StartTestCycle` при активном боевом цикле → отказ (error-возврат, сообщений нет);
  - stale → в текст вошёл ` ⚠ данные от`.
- [ ] **Step 2: run** → FAIL. **Step 3: implement.**
- [ ] **Step 4: run** → PASS. **Step 5: commit** `feat: alarm cycle engine (pure logic)`.

### Task 8: alarm Runner — 30-с тиклуп, восстановление, тест-цикл

**Files:**
- Create: `internal/alarm/runner.go`
- Test: `internal/alarm/runner_test.go`

**Interfaces:**
- Consumes: `Engine` (+ его `StartTestCycle` из Task 7), `schedule.Cache`, `store.AllUsers`.
- Produces:
  - `type Runner struct { … }; NewRunner(eng *Engine, cache *schedule.Cache, st *store.Store, cl clock.Clock) *Runner`;
  - `(*Runner).Recover(ctx) error` — все `store.Alarms()` с `Deadline < now` → `DeleteAlarm` (спека §6 перезапуск);
  - `(*Runner).Run(ctx context.Context)` — блокирующий: тик каждые 30 с выровнено (спит до следующей границы `:00`/`:30`); на тик: `AllUsers`, для уникальных групп `cache.Get` (один на группу), затем `TickUser` по каждому юзеру; ошибки логируются (`slog`), тик не падает;
  - `(*Runner).Stop()` — дожидается тика; graceful.

- [ ] **Step 1: failing test** — `runner_test.go` (fake clock, дискретный прогон шагов 30 с через внутреннюю `tickOnce(ctx)` — экспортируйте её для теста):
  - три юзера одной группы → `cache.Get` вызван 1 раз за тик (fake cache со счётчиком);
  - Restore: SaveAlarm просрочен → `Recover` удалил; активный остался;
  - StartTestCycle (метод из Task 7) delay=60: после 2 тиков (60 с) — 1 сообщение теста; ack (DeleteAlarm) → дальше не шлёт; дедлайн +3 мин → авто-удаление;
  - `tickOnce` при БД-ошибке не паникует.
- [ ] **Step 2: run** → FAIL. **Step 3: implement.**
- [ ] **Step 4: run** → PASS. **Step 5: run all** → PASS. **Step 6: commit** `feat: alarm runner and restart recovery`.

### Task 9: diff engine — канонизация + диф + текст

**Files:**
- Create: `internal/diff/canon.go`, `internal/diff/engine.go`
- Test: `internal/diff/engine_test.go`

**Interfaces:**
- Consumes: `schedule.Schedule/Lesson`.
- Produces:
  - `type Change struct { Date time.Time; DayKey, Df, Dt string; SemMode bool; Slot int; Kind string /* "add"|"del"|"mod" */; Before, After *schedule.Lesson }`
  - `Canonicalize(s *schedule.Schedule) string` — детерминированный JSON: sorted keys по (mode,day,slot); занятие-объект → только `{sbj,teachers,location,type,df,dt}` (аудитории сравниванием по `location` — Review Focus спеки про HTML в `auditories.title`);
  - `Diff(oldS, newS *schedule.Schedule) []Change` — сравнение по каноническим ключам: появился → `add`, пропал → `del`, различие полей → `mod` (поля только различающиеся);
  - `Text(group string, ch []Change) string` — `📋 Изменения в расписании {группа}:` + строки спеки §7 (сессия: `11 янв, пара 3 — …` `добавлена`/`удалена`/`{поле}: было → стало`; семестр: `сб 26 дек, пара 5 — …`, длинный диапазон `с {df} по {dt}`); пустой diff → пустая строка.

- [ ] **Step 1: failing test** — `engine_test.go` (фикстуры Task 2 + программные мутации):
  - identical → `Diff` пуст;
  - добавлен урок в `2027-01-12 / slot 5` → 1×add с нужным Date/Slot;
  - удалён lesson из `2027-01-11/3`;
  - изменён `type` (Зачет→Консультация) → mod, `Before/After` заполнены;
  - изменён только `auditories[0].title` с тем же `location` → diff пуст (Review Focus HTML);
  - изменён `location` → mod;
  - семестр: удаление пары в `Df=2026-09-01, Dt=2027-01-03` → строка `с 2026-09-01 по 2027-01-03`;
  - `Canonicalize` идемпотентен и не зависит от порядка занятия в массиве;
  - `Text` содержит и строку заголовка, и конкретную строку изменения; на пустом — пустая.
- [ ] **Step 2: run** → FAIL. **Step 3: implement.**
- [ ] **Step 4: run** → PASS. **Step 5: commit** `feat: schedule diff engine`.

### Task 10: diff Poller — метки МСК 09/20/22/23 + рассылка

**Files:**
- Create: `internal/diff/poller.go`
- Test: `internal/diff/poller_test.go`

**Interfaces:**
- Consumes: `Fetcher` (Task 6), `Diff/Text`, `store.AllUsers/UsersOfGroup/Snapshot/SaveSnapshot`.
- Produces:
  - `type Notifier interface { SendPlain(chatID int64, text string) error }` (реализация в Task 11);
  - `type Poller struct { … }; NewPoller(cli Fetcher, st *store.Store, notif Notifier, cl clock.Clock) *Poller`
  - `(*Poller).nextMark(from time.Time) time.Time` — следующая из `09:00,20:00,22:00,23:00` МСК строго после `from` (переноситься на завтра при проскоке — Review Focus №5 не про это, но suspend тоже важен);
  - `(*Poller).pollOnce(ctx)` — по каждому юзеру `diff_enabled=1`, уникальные группы: fetch → Parse → compare `Snapshot`:
    - нет снапшота (первый опрос) → только SaveSnapshot;
    - diff непуст → `Text` → `SendPlain` каждому юзеру группы ровно один раз (Review Focus №5), потом SaveSnapshot;
    - diff пуст → SaveSnapshot (обновить) без отправки;
    - ошибка fetch группы — лог, остальные группы идут дальше;
  - `(*Poller).Run(ctx)` — цикл sleep до `nextMark` и `pollOnce`; `(*Poller).Stop()`.

- [ ] **Step 1: failing test** — `poller_test.go` (fake Fetcher/Fake notif, injectable clock): метки после 23:00 → завтра 09:00; после 08:59 → 09:00 того дня; `pollOnce` первый раз — снапшот сохранён, 0 отправок; второй раз без мутации — 0 отправок; с мутацией (мутация через fake fetcher, возвращающий мутнутый fixture) — каждому из 2 юзеров группы ровно по 1 SendPlain; у юзера второй группы — 0; fetch-fail одной группы — другая отработала.
- [ ] **Step 2: run** → FAIL. **Step 3: implement.**
- [ ] **Step 4: run** → PASS. **Step 5: commit** `feat: diff poller on MSK marks`.

### Task 11: telegram слой — API-обёртка, команды, FSM, кнопки, ack

**Files:**
- Create: `internal/telegram/api.go`, `internal/telegram/bot.go`, `internal/telegram/handlers.go`, `internal/telegram/settings.go`, `internal/telegram/sender.go`
- Test: `internal/telegram/handlers_test.go`, `internal/telegram/bot_test.go`

**Interfaces:**
- Consumes: `store` (все репозитории), `schedule.Cache/RenderDay`, `alarm.Engine.StartTestCycle`, `alarm.Sender` (реализация здесь), `diff.Notifier` (реализация здесь).
- Produces:
  - `type InlineKB [][]Btn`; `type Btn struct { Text, Data string }`;
  - `type API interface { SendMessage(chatID int64, text string, kb *InlineKB) error; AnswerCallback(id, text string) error; Updates(ctx context.Context, timeout int) (<-chan Update, error) }`; `type Update struct { ChatID int64; MsgID int; Text string; CallbackData, CallbackID, FirstName, UserName string; FromChatID int64 }` — реализация `tgAPI` над tgbotapi v5 (long polling, offset);
  - `type Sender struct{…}` — реализует `alarm.Sender`: `SendAlarm` → сообщение с inline-кнопкой `ack:{token}`;
  - реализует `diff.Notifier`: `SendPlain` без клавиатуры;
  - `type Bot struct { … }; NewBot(a API, st *store.Store, cache *schedule.Cache, eng *alarm.Engine) *Bot`; `(*Bot).Handle(ctx, u Update) error` — маршрутизация (тестируется, polling — wiring только);
  - Callback-данные: `ack:{token}`; `set:offset:{60|10|5}`; `set:mode:{first|all}`; `set:diff:{1|0}`; `grp:ask`; `test:{60|120|300}`;
  - FSM шаг `await_group` (таблица `dialog_state`): `/start` → приветствие + `Введите код группы (например 241-337)`; текст в шаге → `cache.Get` + `Valid()` (одна выборка) → не та → `Группа не найдена, проверь код (например 241-337)`, шаг сохраняется; верная → `UpsertUser` (дефолты offset 10, first, diff on) + `✅ Группа {код} сохранена` + подсказка `/settings`, диалог удалён; повторный `/start` не сбрасывает настройки (только шаг смены группы);
  - `/settings` → меню inline: `⏰ Интервал (текущий: 10)` [5 мин / 10 мин / 60 мин], `🔔 Режим (текущий)` [только 1-я пара / все пары], `📨 Диф (вкл/выкл)`, `🔁 Сменить группу`, `🧪 Тест`; обработчики callback обновляют пользователя и переиспускают меню (`set:*`);
  - `🧪 Тест` → 3 кнопки задержки (`Через 1 мин`/`2`/`5`) → `test:{N}` → `eng.StartTestCycle`; если юзера нет (не прошёл /start) → «Сначала введи группу через /start»;
  - ack callback: `AlarmByChat` → совпадает `AckToken` и `ChatID == FromChatID` (Review Focus №3 — чужой chat игнорируется тихо, только `AnswerCallback` без текста) → `DeleteAlarm` + `AnswerCallback("Готово")`;
  - `/today`, `/tomorrow` → `cache.Get` + `LessonsOn` (+1 день) + `RenderDay`; ошибку кэша → `⚠ Не удалось получить расписание, попробуй позже`;
  - `/help` — короткий текст со списком команд;
  - неизвестный текст вне FSM → подсказка `/help`.

- [ ] **Step 1: failing test handlers** — `handlers_test.go` (fake API собирает отправленные; temp store; fake cache с фикстурами):
  - `/start` → диалог создан; текст группы `241-337` → юзер сохранён с дефолтами, диалог очищен;
  - невалидная группа (`fake cache` возвращает невалидный Schedule) → сообщение-ошибка, шаг живой;
  - `/settings` → меню отправлено; `set:offset:60` → у юзера 60; `set:mode:all` → все пары; `set:diff:0` → выключен;
  - `test:60` → активный тест-цикл в БД (Test=true, NextFireAt ≈ now+60 с);
  - ack: свой → удалён; чужой chatID с тем же токеном → не удалён (Review Focus №3);
  - `/today` → сообщение содержит `12:20–13:50` и `Проектная деятельность` (фикстуры сессии);
  - `/tomorrow` на дате 2027-01-11 (fake clock) → содержит пары 12-го.
- [ ] **Step 2: run** → FAIL. **Step 3: implement** handler-функции.
- [ ] **Step 4: run** → PASS.
- [ ] **Step 5: failing test bot wiring** — `bot_test.go`: `Handle` маршрутизирует (команда → handler; callback → handler; текст при `await_group` → FSM). **Step 6: run** → PASS. **Step 7: run all** → PASS. **Step 8: commit** `feat: telegram layer (commands, fsm, buttons, ack)`.

### Task 12: main, graceful shutdown, systemd, README

**Files:**
- Create: `cmd/bot/main.go`, `deploy/tgnotifbot.service`, `README.md`
- Test: ручной смоук (чек-лист ниже) + `go build ./...`

**Interfaces:**
- Consumes: всё выше.
- Produces: собранный бинарник `tgnotifbot`; юнит systemd; README (сборка, деплой, переменные).

- [ ] **Step 1: implement main.go** — порядок: `config.Load` → `store.Open` → defer Close → `slog` level → `cache := NewCache(NewClient(), st, RealClock)` → `eng`/`sender`-реализация после API — создать API (tgbotapi.NewBotAPI(Token), UpdateChannel через интерфейс) → `Bot` → alarm `Sender`/diff `Notifier` реализации от API → `Runner.Recover` → goroutines: `Runner.Run(ctx)`, `Poller.Run(ctx)` → основной цикл `Bot` polling; `signal.NotifyContext(SIGTERM, SIGINT)`; по отмене: `Runner.Stop()`, `Poller.Stop()`, дождаться polling — graceful (спека §9).
- [ ] **Step 2: verify wiring build** — `go build -o tgnotifbot ./cmd/bot` → ошибка компиляции = 0.
- [ ] **Step 3: vet** — `go vet ./...` чисто.
- [ ] **Step 4: run all tests** — `go test ./...` PASS.
- [ ] **Step 5: write deploy files** — `deploy/tgnotifbot.service` (по спеке §10: `Restart=always`, `EnvironmentFile=-/etc/tgnotifbot.env`, unprivileged User); `.env.example` уже есть (Task 1); README: сборка `CGO_ENABLED=0 go build -o tgnotifbot ./cmd/bot`, установка юнита, переменные, ручной смоук.
- [ ] **Step 6: commit** `feat: main wiring, systemd unit, readme`.
- [ ] **Step 7: ручной смоук (чек-лист в README, не автоматизирован):** с тестовым токеном: `/start`+группа; `/test` 1 мин → тест-сообщение и кнопка; `/today`; (опционально, на реальной паре) проверка боевого алерта.
