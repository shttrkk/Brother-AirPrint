# Brother AirPrint

**Печать с iPhone на Brother HL-L2300D через старый ASUS RT-N66U.**

A small IPP bridge and fast Apple Raster converter for legacy CUPS on embedded Linux. Developed and physically tested with FreshTomato, Entware and a USB Brother HL-L2300D.

Проект появился из конкретной проблемы: Mac уже печатал через роутер, а iPhone видел принтер, многократно запрашивал его возможности и так и не отправлял задание. Здесь опубликованы собственный IPP-мост на Go, быстрый фильтр Apple Raster → CUPS Raster, тесты и скрипты интеграции с FreshTomato.

Это исследовательская, привязанная к модели реализация. Проверена одна аппаратная связка; универсальная поддержка принтеров пока является направлением развития. Проект не является официальным продуктом Brother или Apple и не проходил сертификацию AirPrint.

## Что получилось

- Печать из системного диалога iOS без работающего рядом Mac, облака и отдельного приложения на телефоне.
- Приём Apple Raster (`image/urf`), включая gzip, через IPP.
- Прямое преобразование URF в монохромный CUPS Raster без тяжёлого прохода через PDF.
- Передача заданий в уже работающую очередь CUPS, затем в brlaser и p910nd.
- Отслеживание состояния задания, передача отмены и подавление некоторых повторных отправок.
- Исправленная ориентация оборота при двусторонней печати на HL-L2300D.
- A4 и A5 проверены физически: сетка 10 мм и контрольные линейки 100 мм сохраняли масштаб 1:1. Letter реализован и проверен на уровне геометрии, отдельный физический тест Letter не задокументирован.
- Автозапуск, watchdog и обход гонок Avahi/D-Bus при загрузке FreshTomato.

В историческом A/B-тесте тяжёлая цепочка занимала около **103 секунд даже для пустой страницы**. После прямого преобразования наблюдались задания с обработкой за несколько секунд. Это результаты конкретного стенда, а не гарантия скорости любого документа или времени выхода листа.

## Проверенный стенд

| Компонент | Версия / модель |
|---|---|
| Роутер | ASUS RT-N66U, MIPS little-endian / softfloat |
| Прошивка | FreshTomato 2025.5 K26MIPSR2 RTN USB AIO-64K |
| Ядро | Linux 2.6.22.19 |
| Пользовательская среда | Entware, `/opt` на USB-накопителе |
| CUPS / cups-filters | 2.2.6 / 1.17.9 |
| Ghostscript | 9.16, нужен для иных CUPS-цепочек, не для прямого URF-пути |
| Avahi | 0.6.32 + D-Bus |
| Принтер / драйвер | Brother HL-L2300D / brlaser v6 |
| Входной растр iOS | W8 grayscale, 600 dpi |

Номер сборки iOS в сохранившихся результатах не зафиксирован. Совместимость с произвольной версией iOS не заявляется.

## Как устроено

```text
iPhone / iPad
  │ Bonjour: _ipp._tcp + _universal subtype
  ▼
airprint-bridge :8636             IPP frontend, job tracking
  │ image/urf + optional gzip
  ▼
CUPS :631 /printers/Brother_HL_L2300D
  ▼
gziptoany → urftoraster-fast → rastertobrlaser
  ▼
socket://127.0.0.1:9100 → p910nd → USB → Brother
```

Сначала нужна физически работающая очередь CUPS. Мост не заменяет драйвер принтера и не исправляет USB-соединение.

## Документация

- [Установка, сборка, проверка и откат](docs/INSTALL.md)
- [История разработки: эксперименты, трудности и выводы](docs/DEVELOPMENT.md)
- [Протокол, растр, статусы и известные ограничения](docs/ARCHITECTURE.md)
- [Диагностика, USB и восстановление ext2](docs/TROUBLESHOOTING.md)
- [Расширение на другие принтеры](docs/ROADMAP.md)
- [Происхождение исходников, проверка и лицензии зависимостей](docs/PROVENANCE.md)

## Сборка и быстрый запуск

На компьютере с Go:

```sh
go mod download
go test ./...
go build -o build/airprint-bridge .
go build -o build/urftoraster-fast ./cmd/urftoraster-fast
```

Для запуска на обычном компьютере с уже работающим CUPS:

```sh
./build/airprint-bridge \
  -listen 0.0.0.0:8636 \
  -backend-http http://127.0.0.1:631/printers/Brother_HL_L2300D \
  -backend-ipp ipp://127.0.0.1:631/printers/Brother_HL_L2300D \
  -public-uri ipp://YOUR-PRINT-HOST.local:8636/ipp/print
```

Эта команда запускает только IPP-мост: URF-фильтр и объявление Avahi устанавливаются отдельно. Сборка для старого MIPS-ядра требует совместимого toolchain — см. [инструкцию](docs/INSTALL.md). Самостоятельно собранные современные бинарники на ядре 2.6.22 не проверены.

## Структура репозитория

```text
main.go                         IPP frontend и состояние заданий
main_test.go                    HTTP/IPP тесты с подставным CUPS
cmd/urftoraster-fast/            декодер Apple Raster, CUPS Raster, тесты
airprint-fast.convs              дополнительный MIME-маршрут CUPS
airprint-bridge.service          пример объявления Avahi
S65airprint-bridge               пример init-скрипта Entware
deploy/                         autorun и watchdog FreshTomato
scripts/diagnose.sh              диагностика без создания заданий
*.test                          сценарии ipptool
docs/                           подробное описание проекта
```

## Ограничения, которые стоит знать заранее

Публично объявлен только `image/urf`. PDF может быть исходным документом приложения iOS, которое само преобразует его в URF. Наличие PDF-пути в коде не означает полноценную поддержку всех MIME-форматов.

Профиль возможностей пока зашит под монохромный Brother. Пункты Draft / Normal / High не выбирают три разных алгоритма качества; проверенный путь — 600 dpi. Программный статус «завершено» означает состояние CUPS, а не подтверждение выхода бумаги датчиком принтера. Имеются упрощения IPP и дедупликации, описанные в [архитектуре](docs/ARCHITECTURE.md).

Сервис без аутентификации предназначен для доверенной локальной сети. Порты 631, 8636 и 9100 не следует публиковать в Интернет. Приватные backup, документы, логи и конфигурация всего роутера в этот репозиторий не включены.

## Похожие проекты и благодарности

AirPrint-мосты существовали до этого проекта. Отличие здесь — практическая адаптация под старый MIPS-роутер, собственный узкий IPP frontend и прямое преобразование Apple Raster для brlaser.

- [OpenPrinting/goipp](https://github.com/OpenPrinting/goipp) — кодирование и декодирование IPP.
- [CUPS](https://github.com/OpenPrinting/cups), [cups-filters](https://github.com/OpenPrinting/cups-filters), [brlaser](https://github.com/pdewacht/brlaser), [Avahi](https://github.com/avahi/avahi) — компоненты печатной системы.
- [sapireli/AirPrint_Bridge](https://github.com/sapireli/AirPrint_Bridge) — мост на macOS.
- [arpancj/airprint](https://github.com/arpancj/airprint) — настройка TomatoUSB.
- [pappl-retrofit](https://github.com/OpenPrinting/pappl-retrofit) — более общий подход к классическим драйверам.

## Лицензия

Собственный код и документация этого репозитория — [MIT](LICENSE). Сторонние компоненты сохраняют свои лицензии; они не перелицензируются и их готовые пакеты сюда не включены. См. [THIRD_PARTY.md](THIRD_PARTY.md).
