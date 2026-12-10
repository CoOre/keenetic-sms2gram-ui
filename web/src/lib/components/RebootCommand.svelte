<script lang="ts">
  import { onMount } from "svelte";
  import { request } from "../api";
  import Icon from "./Icon.svelte";

  type Policy = { name: string; enabled: boolean; revision: string };
  let { allowed }: { allowed: boolean } = $props();
  let saved = $state<Policy>(), draft = $state<Policy>();
  let error = $state(""), notice = $state(""), busy = $state(false);

  async function load() {
    try {
      saved = await request<Policy>("reboot");
      draft = undefined;
      error = "";
    } catch (e) { error = String(e); }
  }
  onMount(() => { void load(); });

  function edit() {
    if (!saved) return;
    draft = { ...saved };
    notice = error = "";
  }

  async function save(e: SubmitEvent) {
    e.preventDefault();
    if (!draft || busy) return;
    busy = true;
    error = "";
    try {
      saved = await request<Policy>("reboot", "PUT", draft);
      draft = undefined;
      notice = "Настройки перезагрузки сохранены";
    } catch (e) { error = String(e); }
    finally { busy = false; }
  }
</script>

<section class="card">
  <div class="card-head"><h2 class="card-title"><Icon name="power"/>Перезагрузка роутера</h2></div>
  <div class="card-body stack-sm">
    {#if error}<div class="callout err" role="alert">{error}<button class="btn sm" onclick={load}>Перечитать</button></div>{/if}
    {#if notice}<div class="callout ok" role="status">{notice}</div>{/if}
    {#if !allowed}<p class="hint-text">Право на перезагрузку можно выдать в разделе <a href="#/trusted-numbers">Доверенные номера</a>.</p>{/if}
    {#if draft}
      <form class="stack" onsubmit={save}>
        <label class="field">Текст SMS для перезагрузки<input class="input mono" required pattern={"/[a-z][a-z0-9_]{0,31}"} bind:value={draft.name} disabled={busy}/></label>
        <label><input type="checkbox" bind:checked={draft.enabled} disabled={busy}/> Включить перезагрузку по SMS</label>
        <span class="hint-text">Роутер перезагрузится при получении точного текста команды с номера с правом перезагрузки. Срок действия SMS — 10 минут.</span>
        <div class="row-wrap"><button class="btn primary" disabled={busy}>Сохранить</button>
          <button type="button" class="btn" disabled={busy} onclick={() => {draft = undefined; error = "";}}>Отмена</button></div>
      </form>
    {:else if saved}
      <div class="lrow row-wrap"><div class="lrow-main"><b class="mono">{saved.name}</b>
        <div class="lrow-meta">{saved.enabled ? "Включена" : "Выключена"}</div></div>
        <button class="btn sm" onclick={edit}>Настроить</button></div>
    {:else if !error}<span class="hint-text">Загрузка настроек…</span>{/if}
  </div>
</section>
