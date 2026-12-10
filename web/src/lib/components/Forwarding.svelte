<script lang="ts">
  import { onMount } from "svelte";
  import { request } from "../api";
  import Icon from "./Icon.svelte";

  type Settings = { chat:string; has_token:boolean; revision:string; mark:boolean; delete:boolean };
  type Channel = "sms" | "telegram";
  let saved = $state<Settings>(), form = $state<Settings>();
  let book = $state<import("../types").Directory>();
  let recipients = $derived(book?.numbers.filter(n => n.forward) ?? []);
  let telegram = $state(false), token = $state("");
  let busy = $state(false), error = $state(""), notice = $state("");
  let testing = $state<Channel | null>(null);
  function show(settings: Settings) {
    saved = settings;
    form = {...settings};

    telegram = settings.has_token || !!settings.chat;
    token = "";
  }
  async function run(action: () => Promise<void>) {
    busy = true;
    error = notice = "";
    try { await action(); } catch(e) { error = String(e); } finally { busy = false; }
  }
  function load() { return run(async () => {book=await request("trusted-numbers"); show(await request("forwarding"));}); }
  onMount(() => {
    void load();
  });
  async function save(e: SubmitEvent) {
    e.preventDefault();
    if (!form) return;
    const body = {...form, telegram, token};
    await run(async () => {
      show(await request("forwarding","PUT",body));
      notice = "Настройки сохранены";
    });
  }
  async function sendTest() {
    if (!testing || !saved) return;
    const body = {channel:testing, revision:saved.revision,trusted_revision:book?.revision};
    testing = null;
    await run(async () => { await request("test","POST",body); notice = "Запрос на отправку принят"; });
  }
</script>

<div class="page stack">
  {#if error}<div class="callout err" role="alert"><Icon name="alert" size={17}/><div class="callout-body">{error}
    <div class="callout-actions"><button class="btn sm" onclick={load}>Перечитать настройки</button></div></div></div>{/if}
  {#if notice}<div class="callout ok" role="status"><Icon name="check" size={17}/>{notice}</div>{/if}
  {#if form}
    <form class="stack" onsubmit={save}>
      <div class="grid-2">
        <div class="card">
          <div class="card-head"><div><h3 class="card-title"><Icon name="connections" size={17}/>SMS</h3><p class="card-sub">Копии входящих сообщений</p></div>
          </div>
          <div class="card-body stack-sm">
            <span>Получателей SMS: {recipients.length}</span><a href="#/trusted-numbers">Доверенные номера</a>
            {#if recipients.length}<div class="row"><button type="button" class="btn sm" disabled={busy} onclick={() => testing = "sms"}><Icon name="upload" size={14}/>Тест SMS</button></div>{/if}
          </div>
        </div>
        <div class="card">
          <div class="card-head"><div><h3 class="card-title"><Icon name="route" size={17}/>Telegram</h3><p class="card-sub">Пересылка через бота</p></div>
            <div class="card-head-actions"><button type="button" class="toggle" class:on={telegram} role="switch" aria-label="Пересылать в Telegram" aria-checked={telegram} disabled={busy} onclick={() => telegram = !telegram}></button></div>
          </div>
          <div class="card-body stack-sm">
            {#if telegram}
              <div class="field"><label for="bot-token">Токен бота</label><input id="bot-token" class="input mono" type="password" autocomplete="off" disabled={busy} required={!form.has_token} placeholder={form.has_token ? "Токен задан" : "Токен от BotFather"} bind:value={token}/></div>
              <div class="field"><label for="telegram-chat">Чат или чат_тема</label><input id="telegram-chat" class="input mono" required disabled={busy} bind:value={form.chat}/></div>
            {:else}<span class="hint-text">Канал выключен</span>{/if}
            {#if saved?.has_token && saved.chat}<div class="row"><button type="button" class="btn sm" disabled={busy} onclick={() => testing = "telegram"}><Icon name="upload" size={14}/>Тест Telegram</button></div>{/if}
          </div>
        </div>
      </div>
      <div class="card">
        <div class="card-head"><h3 class="card-title"><Icon name="advanced" size={17}/>После пересылки</h3></div>
        <div class="card-body">
          {#each [{key:"mark" as const,label:"Пометить оригинал прочитанным"}, {key:"delete" as const,label:"Удалить оригинал"}] as rule}
            <div class="toggle-row"><div class="toggle-text"><b>{rule.label}</b></div>
              <button type="button" class="toggle" class:on={form[rule.key]} role="switch" aria-label={rule.label} aria-checked={form[rule.key]} disabled={busy} onclick={() => { if (form) form[rule.key] = !form[rule.key]; }}></button>
            </div>
          {/each}
          <hr class="divider"/>
          <button class="btn primary" type="submit" disabled={busy}><Icon name="save" size={15}/>Сохранить настройки</button>
        </div>
      </div>
    </form>
  {:else if !error}<p class="hint-text">Загрузка настроек…</p>{/if}
  {#if testing && saved}
    <div class="modal-scrim"><div class="modal" role="dialog" aria-modal="true" aria-labelledby="test-title">
      <div class="modal-head"><div class="modal-icon"><Icon name="upload" size={19}/></div><div><h3 id="test-title">Отправить тестовое сообщение?</h3>
        <p>{testing === "sms" ? "SMS получат " + recipients.map(n => n.number).join(", ") : "Telegram в чат " + saved.chat}</p></div></div>
      <div class="modal-foot"><button class="btn ghost" onclick={() => testing = null}>Отмена</button><button class="btn primary" onclick={sendTest}>Отправить</button></div>
    </div></div>
  {/if}
</div>
