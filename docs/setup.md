# Настройка Entware и sms2gram

В CLI KeeneticOS команда `show version` показывает модель, версию ОС и архитектуру. Команда `show media` выводит доступные накопители. Для нового устройства aarch64 используйте [установщик панели](../README.md#новый-роутер-без-настроенной-entware). При ручной установке Entware выбор диска зависит от модели. [Инструкция Netcraze для Hopper DSL NC-3611](https://support.netcraze.ru/hopper-dsl/nc-3611/ru/18482-installing-opkg-entware-in-the-router-s-internal-memory.html).

## Установка пакета в действующую Entware

Откройте `exec sh` в CLI роутера. Выполните `opkg print-architecture`. Следующие команды рассчитаны на пакетную архитектуру `aarch64-3.10`. Если репозиторий feedly уже подключён, достаточно выполнить `opkg update` и `opkg install sms2gram`.

```sh
opkg update
opkg install curl ca-certificates wget-ssl
mkdir -p /opt/etc/opkg
printf '%s\n' 'src/gz feedly_aarch64-3.10 https://spatiumstas.github.io/feedly/aarch64-3.10' > /opt/etc/opkg/feedly.conf
opkg update
opkg install sms2gram
opkg status sms2gram
```

Команда `sms2gram` открывает настройки пакета. Конфигурация хранится в `/opt/root/sms2gram/config.conf`. Настройка каналов и список возможностей пакета приведены в [документации sms2gram](https://github.com/spatiumstas/sms2gram).

После установки пакета [добавьте панель в действующую Entware](../README.md#entware-и-sms2gram-уже-установлены). Для пересылки по SMS добавьте получателя в "Доверенные номера". Для Telegram укажите токен бота и чат в настройках пересылки. Отправьте тест через выбранный канал и проверьте получение сообщения.
