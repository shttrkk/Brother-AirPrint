# Установка и откат

Это инструкция для уже установленного Entware и работающей очереди Brother.
Скрипты не форматируют накопитель и не устанавливают драйвер за пользователя.
Имена сервисов и пути относятся к проверенному FreshTomato-стенду.

## 1. Проверить нижний уровень

На роутере проверьте `/opt`, USB и очередь:

```sh
mount
cat /proc/bus/usb/devices
/opt/bin/lpstat -p -a -v
```

Нужна очередь `Brother_HL_L2300D` с PPD brlaser v6 и URI
`socket://127.0.0.1:9100`. Пример создания **новой**, ещё не существующей
очереди с заранее подготовленным PPD:

```sh
/opt/sbin/lpadmin -p Brother_HL_L2300D -E \
  -v socket://127.0.0.1:9100 -P /path/to/HL-L2300D.ppd
```

Не выполняйте эту команду поверх рабочей очереди без необходимости.
`rastertobrlaser` должен быть исполняемым бинарником именно для вашей CPU/ABI.
Один PPD не заменяет фильтр. На FreshTomato USB printing/p910nd должен быть
включён; на исходном стенде двунаправленное копирование p910nd отключено.

Сначала подтвердите физическую печать PDF через CUPS с компьютера. Если этот
путь не работает, добавлять AirPrint frontend пока рано.

## 2. Сохранить настройки

На роутере создайте новую точку восстановления; имя каталога с датой должно
быть свободно. Копии нужны и вне USB-накопителя.

```sh
STAMP=$(date +%Y%m%d-%H%M%S)
SAVE=/tmp/mnt/ENTWARE/backup-before-brother-airprint-$STAMP
mkdir "$SAVE" && cp -pR /opt/etc/cups /opt/etc/avahi "$SAVE/"
```

Также сохраните существующие `/opt/sbin/airprint-bridge`,
`/opt/lib/cups/filter/urftoraster-fast`, `S65airprint-bridge` и
`/opt/share/cups/mime/airprint-fast.convs`, если они уже установлены.
Для согласованного снимка `printers.conf` остановите CUPS в окно обслуживания.
Не публикуйте полный архив Entware/NVRAM: он может содержать приватные данные.

## 3. Собрать собственные бинарники

На компьютере разработчика:

```sh
go mod download
go test ./...
go test -race ./...
go vet ./...
go build -trimpath -o build/airprint-bridge .
go build -trimpath -o build/urftoraster-fast ./cmd/urftoraster-fast
```

Для Linux MIPS little-endian / softfloat переменные сборки:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=mipsle GOMIPS=softfloat \
  go build -trimpath -ldflags='-s -w' -o build/airprint-bridge-mipsle .
CGO_ENABLED=0 GOOS=linux GOARCH=mipsle GOMIPS=softfloat \
  go build -trimpath -ldflags='-s -w' -o build/urftoraster-fast-mipsle ./cmd/urftoraster-fast
```

**Важно для Linux 2.6.22:** правильной архитектуры ELF недостаточно.
Исторически рабочая сборка использовала Go 1.15 с `GOMIPS=softfloat`.
Современный Go может требовать более новое ядро. Код оставлен с `go 1.15`
в go.mod, но совместимость новой сборки с древним ядром нужно проверять
отдельно. Старый toolchain используйте только в изолированной среде сборки;
его runtime давно не поддерживается. Новые публичные бинарные релизы для
старого ядра пока не подготовлены. CI проверяет код, а не физический MIPS.

Публичные исходники восстановлены из истории патчей, отформатированы, имеют
обезличенные defaults и не заявляются побайтово идентичными старым бинарникам.
Существующий рабочий роутер не обновляется этой публикацией.

## 4. Установить фильтр и MIME-маршрут

Перенесите **совместимые с роутером** бинарники на него. Остановите печать перед
заменой исполняемых файлов. Разместите их как:

```text
/opt/sbin/airprint-bridge
/opt/lib/cups/filter/urftoraster-fast
```

Оба файла должны иметь mode 755. Скопируйте `airprint-fast.convs` в
`/opt/share/cups/mime/airprint-fast.convs`. Его содержимое:

```text
image/urf application/vnd.cups-raster 1 urftoraster-fast
```

CUPS должен уже распознавать `image/urf` и иметь `gziptoany` для сжатых
заданий. Если отсутствует MIME-тип URF, создайте отдельный дополнительный
`.types` в каталоге MIME вашей сборки CUPS, сохранив прежние файлы:

```text
image/urf urf string(0,UNIRAST<00>)
```

Не заменяйте системные `mime.types`/`mime.convs` целиком. В PPD оставьте
драйвер `rastertobrlaser` и `cupsBackSide: Rotated`; проверьте PageSize и
ImageableArea по [таблице](ARCHITECTURE.md). При обновлении MIME нужен рестарт
только CUPS, не всего роутера.

## 5. Настроить endpoint

В `S65airprint-bridge`:

- backend HTTP и IPP должны указывать на ту же очередь CUPS;
- `public-uri` должен содержать IP/имя, доступное с iPhone, не loopback;
- порт моста — 8636, путь — `/ipp/print`.

Поместите скрипт в `/opt/etc/init.d/S65airprint-bridge`, mode 755.
Публичный пример использует `rt-n66u-airprint.local`; замените его для
своей сети. Backend по умолчанию использует `127.0.0.1`.

Если запросы используют имя CUPS, добавьте только нужные имена в ServerAlias
его существующего конфига. Не включайте `ServerAlias *` и не открывайте
административный интерфейс всем сетям. Старые конфиги могут содержать
неподдерживаемые директивы: сначала `cupsd -t`, затем рестарт и логи.

## 6. Объявить AirPrint в Avahi

Пример `airprint-bridge.service` установите в
`/opt/etc/avahi/services/airprint-bridge.service`. Для исходного hostname
в `avahi-daemon.conf` используется:

```ini
[server]
host-name=rt-n66u-airprint
use-ipv4=yes
```

Сохраните остальные нужные настройки своего Avahi. Само включение IPv6 на
исходном стенде не было доказанным исправлением проблемы iOS.

В объявлении обязательна согласованность:

```text
port = 8636
rp = ipp/print
pdl = image/urf
URF = CP1,IS1-4-5-19,MT1-2-3-4-5-6,RS600,V1.4,W8,DM1
type = _ipp._tcp
subtype = _universal._sub._ipp._tcp
```

Используйте уникальный UUID для установки, одинаковый в `main.go` и Avahi;
пока для его смены нужно пересобрать код. Название `iPhone NEW` в примере —
исторический остаток борьбы с кешированием, его можно заменить в service-файле.
Уберите старое дублирующее объявление именно этой очереди после backup;
другие принтеры не трогайте. Перезапустите Avahi.

## 7. Проверить до установки автозапуска

```sh
/opt/etc/init.d/S60cupsd restart
/opt/etc/init.d/S65airprint-bridge start
/opt/etc/init.d/S42avahi-daemon restart
/opt/bin/lpstat -p Brother_HL_L2300D -a Brother_HL_L2300D
```

С компьютера с `ipptool` и `dns-sd`:

```sh
ipptool -tv ipp://YOUR-PRINT-HOST.local:8636/ipp/print ios-capabilities.test
dns-sd -B _ipp._tcp,_universal local.
dns-sd -L 'Brother HL-L2300D iPhone NEW' _ipp._tcp local.
```

В `ipptool` нужен `successful-ok`; отдельно проверьте endpoint CUPS. Отправьте
одну страницу с iPhone и сопоставьте bridge ID, backend ID и `Job completed`.
Проверьте две страницы long-edge, A4 и A5 на бумаге соответствующего формата,
размеры контрольных отрезков и отсутствие обрезания содержимого.

Сценарий `bridge-lifecycle.test` создаёт и отменяет пустое логическое задание;
`ios-capabilities.test` и `ios-initial.test` только запрашивают атрибуты.
Успешная проверка атрибутов не заменяет физический тест.

## 8. Автозапуск FreshTomato

В корне USB-тома должен быть каталог `opt`; mount point в примере —
`/tmp/mnt/ENTWARE`. Не запускайте скрипт для произвольного другого накопителя.

Из перенесённого на роутер каталога `deploy`:

```sh
sh install-persistence.sh /tmp/mnt/ENTWARE
```

Скрипт сохраняет прежний autorun/watchdog, ставит `00-entware-airprint.autorun`
в корень тома, watchdog в `/opt/sbin`, его RAM-копию в `/tmp` и cron раз в две
минуты. Autorun делает bind `/opt`, запускает Entware и поддерживает Avahi в
первые три минуты загрузки с шагом 30 секунд.

Autorun перезапускает **все сервисы rc.unslung**, а не только печать. На
роутере с другими Entware-службами изучите его перед установкой. Этот workflow
проверен на исходной прошивке, не является универсальным для OpenWrt/systemd.

## Откат

Остановите мост, уберите его cron и восстановите только изменённые вами
файлы из своего `SAVE`, сохранив новые как отдельную копию для анализа:

```sh
cru d AirPrintWatchdog
/opt/etc/init.d/S65airprint-bridge stop
```

Чтобы отменить autorun, переместите установленный файл из корня тома в свой
backup-каталог (расширение `.autorun` в корне запускает его повторно).
Восстанавливайте CUPS-конфиги только при остановленном CUPS. Верните прежний
MIME-маршрут/фильтр и объявление Avahi; затем запустите соответствующие службы.
Не удаляйте рабочую очередь, p910nd или весь Entware. Если устанавливались
поверх существующего моста, восстановите его старый скрипт и watchdog.
