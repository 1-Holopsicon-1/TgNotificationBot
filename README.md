# TgNotifBot

Telegram-бот для расписания МАМИ (dmami): присылает алерты перед парами, уведомляет
об изменениях расписания и отвечает на команды `/today`, `/tomorrow`, `/week`, `/session`, `/test`.
Работает в личных чатах, а также в группах и темах форумов (см. «Группы и темы»).

Бот работает одним процессом: long-polling Telegram API, SQLite-файл рядом,
фоновые циклы тревог (каждые 30 секунд) и опроса изменений расписания
(09:00, 20:00, 22:00, 23:00 МСК). При SIGTERM/SIGINT завершается аккуратно:
дожидается текущих шагов и закрывает БД.

## Сборка

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o tgnotifbot ./cmd/bot
```

Драйвер SQLite pure-Go (`modernc.org/sqlite`), поэтому CGO не нужен; tzdata
встроена в бинарник (`time/tzdata`).

Проверки:

```sh
go vet ./...
gofmt -l .
go test ./... -count=1
```

## Установка

```sh
sudo useradd --system --home-dir /var/lib/tgnotifbot --shell /usr/sbin/nologin tgnotifbot
sudo install -m 0755 tgnotifbot /usr/local/bin/tgnotifbot

sudo install -m 0644 deploy/tgnotifbot.service /etc/systemd/system/tgnotifbot.service
sudo install -m 0600 /dev/null /etc/tgnotifbot.env
sudoedit /etc/tgnotifbot.env   # BOT_TOKEN=<токен от @BotFather>

sudo systemctl daemon-reload
sudo systemctl enable --now tgnotifbot
sudo journalctl -u tgnotifbot -f
```

Юнит создаёт `/var/lib/tgnotifbot` через `StateDirectory=tgnotifbot` и хранит БД в
`/var/lib/tgnotifbot/tgnotifbot.db`. В `/etc/tgnotifbot.env` достаточно указать
`BOT_TOKEN` (остальные переменные имеют значения по умолчанию).

Для локального запуска:

```sh
cp .env.example .env   # заполнить BOT_TOKEN
set -a; . ./.env; set +a
./tgnotifbot
```

## NixOS (flake)

Репозиторий собирается flake'ом (пакет + NixOS-модуль):

```nix
# flake.nix сервера
inputs.tgnotifbot = {
  url = "github:1-Holopsicon-1/TgNotificationBot";
  inputs.nixpkgs.follows = "nixpkgs";
};
# в modules:
#   tgnotifbot.nixosModules.default
```

Модуль (`nix/module.nix`) поднимает сервис `tgnotifbot` (StateDirectory=tgnotifbot,
БД в `/var/lib/tgnotifbot`) и опционально — netns-схему с AmneziaWG
(`services.tgnotifbot.vpn.enable`), которая повторяет `deploy/vpn/`: бот живёт в
private netns `tgawg`, default route у netns — напрямую (через veth на хост), а
туннель AWG несёт только `vpn.tunnelCidrs` (по умолчанию — диапазоны Telegram +
резолверы netns). Сайт расписания (rasp.dmami.ru) при любых сменах IP не может
попасть в туннель — он всегда идёт напрямую (fail-closed только для Telegram).

Секреты — через sops-nix:

```nix
services.tgnotifbot = {
  enable = true;
  tokenFile = config.sops.secrets."tgnotifbot/token".path;  # файл: BOT_TOKEN=<токен>
  vpn = {
    enable = true;
    configFile = config.sops.secrets."tgnotifbot/awg-conf".path;  # awg.conf, format = "binary"
  };
};
```

Быстрая сборка пакета руками: `nix build`. Тесты выполняются в nix-сборке
(`go test ./...`), плюс отдельный check shell-скриптов: `nix build .#checks.<system>.tgnotifbot-sanitize`.

## Переменные окружения

| Переменная | Обязательна | По умолчанию | Назначение |
|---|---|---|---|
| `BOT_TOKEN` | да | — | Токен Telegram-бота от @BotFather. Без него процесс выходит с ошибкой. |
| `NOTIF_DB` | нет | `./tgnotifbot.db` | Путь к файлу SQLite. |
| `NOTIF_LOG_LEVEL` | нет | `info` | Уровень логов: `debug`, `info`, `warn`, `error`. Неизвестное значение → `warn`. |

## Команды

- `/start` — указать группу (в группе-форуме — внутри нужной темы).
- `/settings` — настройки уведомлений (интервал, период повтора будильника 1/2/3 мин,
  режим: только 1-я пара / все пары / только сессия, диф, смена группы, тест, кнопка
  «📅 Сессия»). В режиме «только сессия» уведомления приходят только в сессионный
  период (как «все пары»), вне сессии — тишина.
- `/today`, `/tomorrow` — пары сегодня/завтра с временами, местами и ссылками.
- `/week` — расписание на неделю (пн–вс, МСК), только дни с парами; если пар нет —
  «На этой неделе пар нет 🌴».
- `/session` — полный список сессии: даты, слоты с временами, предметы с типами,
  ссылки на вебинары. Длинный список приходит несколькими сообщениями.
- `/diff` — последние изменения расписания с последнего опроса: `🕓 Обновлено
  HH:MM МСК дд.мм` и текст рассылки; если изменений не было — «Изменений с
  последнего опроса не зафиксировано 🤷».
- `/test` — тестовое уведомление (задержка 1/2/5 мин).
- `/help` — короткая справка.

## Группы и темы

Бот поддерживает групповые чаты и темы (ветки) форумов. Каналы не поддерживаются:
обновления из каналов игнорируются.

- Добавьте бота в нужный групповой чат с правом писать сообщения (для форума —
  в группу и в нужную ветку).
- Отправьте `/start` **внутри той ветки (темы)**, куда должны приходить
  уведомления, и введите код группы (например `241-337`). Бот подтвердит:
  «✅ Группа 241-337 сохранена — уведомления придут сюда за 10 мин до каждого события (пара или экзамен)».
- Группы без тем не привязываются: `/start` вне ветки отвечает подсказкой
  «напишите /start внутри той ветки (темы), куда слать уведомления» и ничего
  не сохраняет. Повторный `/start` в другой ветке просто меняет тему привязки.
- Настройки в группе фиксированные: алерт за 10 мин до каждого события (пара или экзамен),
  диф включён. Исключение — режим уведомлений: `/settings` в группе показывает
  меню из двух кнопок «Все пары» / «Только сессия»; после выбора режима меню
  удаляется (это и есть подтверждение нажатия), а новый режим сохраняется и
  переживает повторную привязку темы.
- Групповой алерт приходит **один раз** за 10 мин до каждого события (пара или экзамен), без
  кнопок и повторов, в привязанную тему форума.
- `/test` в группе работает: выберите задержку 1/2/5 мин — тест-сообщение
  придёт в тему без кнопки подтверждения.
- Диф расписания (`📋 Изменения в расписании …`) тоже доставляется в группу
  и её тему.
- `/today`, `/tomorrow`, `/week`, `/session`, `/diff`, `/help` работают в группах как обычно.
- Адресация: алерты приходят в привязанную ветку; ответы на команды — там, где вы написали; диф-рассылка — в привязанную ветку.

## Ручной смоук-чеклист

1. Создать тестового бота у @BotFather, прописать `BOT_TOKEN` и запустить бота.
2. Отправить боту `/start`, ввести код группы (например `241-337`) — бот
   подтверждает сохранение настроек и задаёт вопрос «Включить только для сессии
   уведомления?» с кнопками «Да — только сессия» / «Нет, как настроено»; ответить
   на вопрос о сессии.
3. Написать боту в личку и проверить команды:
   - `/settings` — меню интервала/периода повтора (1/2/3 мин)/режима (включая «только сессия»)/диффа/смены группы;
   - `/test` → выбрать задержку 1 мин → приходит тест-сообщение с кнопкой
     подтверждения, повтор с выбранным периодом (по умолчанию раз в 60 с) до нажатия/дедлайна +3 мин;
   - `/today` — пары сегодня с временами и местами;
   - `/tomorrow` — пары завтра;
   - `/week` — неделя целиком;
   - `/session` — полный список сессии с ссылками;
   - `/diff` — последний отчёт об изменениях расписания.
4. (Опционально) на реальной паре с известным временем: временно увеличить offset
   в `/settings` и убедиться, что приходит боевой алерт с кнопкой «Ок 👌»;
   нажатие подтверждает и прекращает повторы.
5. Группа/тема: добавить бота в групповой чат (для форума — нужную ветку),
   отправить `/start` внутри ветки и ввести код группы — приходит подтверждение;
   `/settings` в группе показывает меню выбора режима («Все пары» / «Только сессия»),
   после нажатия меню удаляется и режим сохраняется; `/test` в группе
   → выбрать задержку → тест приходит в ветку без кнопки. `/start` вне ветки
   отвечает подсказкой и не сохраняет группу. Дождаться T−10 мин до старта пары
   (или проверить по `/test`) — групповой алерт приходит в ветку один раз, без
   кнопок и повторов; при изменении расписания диф приходит в ту же ветку.

### VPN: только сервис через AmneziaWG (netns)

Бот работает в приватном network namespace `tgawg`, внутри которого поднят туннель
AmneziaWG; default route внутри неймспейса — только туннель (fail-closed: туннель упал —
трафик стоит, а не уходит мимо VPN). NAT наружных UDP-пакетов — на хосте; внутренний
трафик NAT'ит ваш AWG-сервер. Хостовые роуты не затрагиваются (`Table = off` enforced).

```bash
# 1. Установить amneziawg (демон + awg-quick) — официальные пакеты Amnezia
#    для вашего дистрибутива (repo.amnezia.org / PPA amnezia).
#    Конфиг формата AWG 4.0 (S3/S4, I1–I5, HeaderProtectionKey, диапазоны)
#    требует актуальную сборку; старые пакеты скажут unknown attribute — сообщите.

# 2. Положить конфиг и скрипты
sudo mkdir -p /etc/tgnotifbot /usr/local/lib/tgnotifbot
sudo install -m 600 awg.conf /etc/tgnotifbot/awg.conf
sudo install -m 755 deploy/vpn/amnezia-netns-up.sh deploy/vpn/amnezia-netns-down.sh /usr/local/lib/tgnotifbot/
sudo install -m 644 deploy/vpn/amnezia-netns.service /etc/systemd/system/

# 3. Юнит бота с netns (вместо обычного tgnotifbot.service)
sudo install -m 644 deploy/tgnotifbot.service.awg /etc/systemd/system/tgnotifbot.service

# 4. Запуск и проверка
sudo systemctl daemon-reload
sudo systemctl enable --now amnezia-netns
sudo systemctl restart tgnotifbot
systemctl status amnezia-netns tgnotifbot
journalctl -u amnezia-netns -b        # лог bring-up
ip netns exec tgawg ip addr           # внутри ns: wg-интерфейс tgnotifbot
ip netns exec tgawg curl -s https://api.telegram.org/ -o /dev/null -w '%{http_code}\n'

# Откат VPN (без потери бота):
sudo systemctl stop tgnotifbot amnezia-netns && \
  sudo install -m 644 deploy/tgnotifbot.service /etc/systemd/system/ && \
  sudo systemctl daemon-reload && sudo systemctl start tgnotifbot
```

Конфиг в `/etc/tgnotifbot/awg.conf` — источник истины; при его обновлении:
`sudo systemctl restart amnezia-netns` (скрипт пересобирает санизированную копию
в `/etc/amnezia/awg/tgnotifbot.conf` c `Table = off` и без строки DNS).
