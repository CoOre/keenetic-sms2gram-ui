<script lang="ts">
  import { onMount } from "svelte";
  import Icon from "./Icon.svelte";
  import { request } from "../api";
  type Diagnostics = { boot:string; uptime:string; events:{source:string; detail:string; at?:string}[]; package_log:boolean; system_log:boolean };
  let data = $state<Diagnostics>(), error = $state("");
  onMount(async () => {
    try { data = await request<Diagnostics>("diagnostics"); } catch (e) { error = String(e); }
  });
</script>
<div class="page stack">
  {#if error}<div class="callout err" role="alert"><Icon name="alert" size={17}/>{error}</div>
  {:else if !data}<p class="hint-text">Загрузка…</p>
  {:else}
    <div class="card">
      <div class="card-head"><h3 class="card-title"><Icon name="power" size={17}/>Загрузка роутера</h3></div>
      <div class="card-body stack-sm">
        <div class="lrow"><div class="lrow-main"><div class="lrow-title">Идентификатор загрузки</div><div class="lrow-meta boot">{data.boot || "Нет данных"}</div></div></div>
        <div class="row"><span class="hint-text">Время работы</span><b class="mono">{data.uptime ? Math.floor(Number(data.uptime.split(" ")[0])/60) + " мин" : "Нет данных"}</b></div>
      </div>
    </div>
    <div class="card flush">
      <div class="card-head"><div><h3 class="card-title"><Icon name="diagnostics" size={17}/>Журнал событий</h3><p class="card-sub">Пересылка SMS и обработчики роутера</p></div></div>
      <div class="card-body stack-sm">
        {#if !data.package_log || !data.system_log}<div class="callout warn"><Icon name="warn" size={17}/>Часть журналов недоступна.</div>{/if}
        {#if data.events.length}
          <div class="terminal">{#each data.events as event}<div><span class="l-dim">{event.at || ""}</span> <span class="l-accent">[{event.source}]</span> {event.detail}</div>{/each}</div>
        {:else}<div class="empty"><div class="empty-icon"><Icon name="diagnostics" size={20}/></div><h4>Нет доступных событий</h4></div>{/if}
      </div>
    </div>
  {/if}
</div>
<style>.boot {overflow-wrap:anywhere;display:block;}</style>
