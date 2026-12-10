<script lang="ts">
  import { onMount } from "svelte";
  import Icon from "./Icon.svelte";
  import { request } from "../api";
  import type { Directory } from "../types";
  let book = $state<Directory>(), busy = $state(false), error = $state(""), notice = $state("");
  const permissions = [
    { key: "forward", label: "Получать SMS" },
    { key: "commands", label: "Отправлять команды" },
    { key: "scripts", label: "Запускать скрипты" },
    { key: "reboot", label: "Перезагружать роутер" },
  ] as const;

  async function load() {
    busy = true;
    try { book = await request<Directory>("trusted-numbers"); error = notice = ""; }
    catch (e) { error = String(e); } finally { busy = false; }
  }
  async function save(e: SubmitEvent) {
    e.preventDefault();
    busy = true; notice = error = "";
    try { book = await request<Directory>("trusted-numbers", "PUT", book); notice = "Номера сохранены"; }
    catch (e) { error = String(e); } finally { busy = false; }
  }
  onMount(load);
</script>
<div class="page stack">
  {#if error}<div class="callout err" role="alert">{error}<button class="btn sm" onclick={load}>Перечитать</button></div>{/if}
  {#if notice}<div class="callout ok" role="status">{notice}</div>{/if}
  {#if book}
    <form class="card directory" onsubmit={save}>
      <div class="card-head toolbar">
        <h2 class="card-title"><Icon name="shield" />Номера и права</h2>
        <button type="button" class="btn sm" disabled={busy}
          onclick={() => book?.numbers.push({number:"", forward:false, commands:false, scripts:false, reboot:false})}>
          <Icon name="plus" size={14} />Добавить номер
        </button>
      </div>
      {#if book.numbers.length}
        <div class="columns headings" aria-hidden="true">
          <span>Номер телефона</span>
          {#each permissions as permission}<span>{permission.label}</span>{/each}
        </div>
        {#each book.numbers as row, i (row)}
          <div class="columns entry">
            <label class="phone">
              <span class="mobile-label">Номер телефона</span>
              <input class="input mono" type="tel" placeholder="+7…" aria-label={"Номер телефона, строка " + (i + 1)}
                bind:value={row.number} required disabled={busy} />
            </label>
            {#each permissions as permission}
              <label class="permission">
                <span class="mobile-label">{permission.label}</span>
                <input type="checkbox" class="switch" disabled={busy} bind:checked={row[permission.key]}
                  aria-label={permission.label + ", " + (row.number || "новый номер")} />
              </label>
            {/each}
            <button type="button" class="btn ghost icon remove" title="Удалить номер"
              aria-label={"Удалить номер " + row.number} disabled={busy} onclick={() => book?.numbers.splice(i, 1)}>
              <Icon name="trash" />
            </button>
          </div>
        {/each}
      {:else}
        <p class="empty">Доверенных номеров пока нет.</p>
      {/if}
      <div class="actions">
        <p class="hint-text">Получателям SMS также приходит уведомление о включении роутера.</p>
        <button class="btn primary" disabled={busy}><Icon name="save" size={15} />Сохранить</button>
      </div>
    </form>
  {:else if !error}<p>Загрузка номеров…</p>{/if}
</div>

<style>
  .directory { container-type: inline-size; }
  .toolbar, .actions { justify-content: space-between; gap: 12px; flex-wrap: wrap; }
  .columns {
    display: grid;
    grid-template-columns: minmax(155px, 1.5fr) repeat(4, minmax(0, 1fr)) 36px;
    align-items: center;
    gap: 12px;
    padding-inline: var(--pad);
  }
  .headings {
    background: var(--surface-2);
    color: var(--text-dim);
    padding-block: 10px;
    font-size: 12px;
    line-height: 1.35;
    text-align: center;
  }
  .headings span:first-child { text-align: left; }
  .entry { padding-block: 12px; border-top: 1px solid var(--border-soft); }
  .mobile-label { display: none; }
  .phone { min-width: 0; }
  .permission { display: flex; justify-content: center; align-items: center; min-height: 38px; cursor: pointer; }
  .switch {
    appearance: none;
    width: 38px;
    height: 22px;
    flex: none;
    padding: 2px;
    margin: 0;
    border-radius: 20px;
    border: 1px solid var(--border-strong);
    background: var(--surface-3);
    cursor: pointer;
  }
  .switch::before { content: ""; display: block; width: 16px; height: 16px; border-radius: 50%; background: var(--text-dim); }
  .switch:checked { background: var(--accent); border-color: var(--accent); }
  .switch:checked::before { background: white; transform: translateX(16px); }
  .switch:focus-visible { outline: 2px solid var(--accent-text); outline-offset: 3px; }
  .switch:disabled { opacity: .5; }
  .remove { justify-self: end; }
  .actions { display: flex; align-items: center; border-top: 1px solid var(--border-soft); padding: 14px var(--pad); }
  .actions p { margin: 0; }
  .empty { margin: 0; }
  @container (max-width: 640px) {
    .headings { display: none; }
    .entry { grid-template-columns: 1fr 36px; gap: 0 12px; padding-block: 16px; }
    .mobile-label { display: block; }
    .phone { grid-column: 1; }
    .phone span { margin-bottom: 5px; font-size: 12px; color: var(--text-dim); }
    .remove { grid-column: 2; grid-row: 1; align-self: end; }
    .permission { grid-column: 1 / -1; justify-content: space-between; font-size: 13px; }
    .phone + .permission { margin-top: 8px; }
    .actions p { flex: 1 1 230px; }
  }
</style>
