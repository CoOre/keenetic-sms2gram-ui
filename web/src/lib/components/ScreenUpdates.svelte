<script lang="ts">
  import { request } from "../api";
  import Icon from "./Icon.svelte";
  let { version }: {version:string} = $props();
  let release = $state<{available:boolean; latest:string; notes:string}>();
  let busy = $state(false), error = $state(""), restarting = $state(false);
  async function check() {
    busy = true; error = "";
    try { release = await request("update"); } catch(e) { error = String(e); }
    finally { busy = false; }
  }
  async function install() {
    if (!release?.available) return;
    busy = true; error = "";
    try { await request("update","POST",{version:release.latest}); restarting = true; }
    catch(e) { error = String(e); } finally { busy = false; }
  }
</script>
<div class="page stack">
  <div class="card flush">
    <div class="card-head"><h3 class="card-title"><Icon name="download" size={17}/>Обновления</h3>
      <div class="card-head-actions"><button class="btn sm" disabled={busy || restarting} onclick={check}><Icon name="refresh" size={14}/>Проверить сейчас</button></div>
    </div>
    <div class="card-body stack-sm">
      <div class="lrow">
        <div class="lrow-main"><b class="lrow-title">sms2gram-ui</b><div class="lrow-meta">{version}{#if release?.available} → {release.latest}{/if}</div></div>
        {#if release && !release.available}<span class="pill ok">актуально</span>{/if}
      </div>
      {#if release?.notes}<details><summary>Что нового</summary><p class="notes">{release.notes}</p></details>{/if}
      {#if release?.available}<div class="row"><button class="btn primary" disabled={busy || restarting} onclick={install}><Icon name="download"/>Обновить панель</button></div>{/if}
      {#if error}<div class="callout err" role="alert"><Icon name="alert"/>{error}</div>{/if}
      {#if restarting}<div class="callout ok"><Icon name="check"/>Панель перезапускается. Обновите страницу через несколько секунд.</div>{/if}
    </div>
  </div>
</div>
<style>.notes{white-space:pre-wrap;overflow-wrap:anywhere}summary{cursor:pointer;color:var(--accent-text)}</style>
