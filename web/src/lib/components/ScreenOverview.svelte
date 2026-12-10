<script lang="ts">
  import type { Observation, Overview } from "../types";
  import Icon from "./Icon.svelte";
  import InboxCard from "./InboxCard.svelte";
  let { data, error }: { data: Overview | null; error: string } = $props();
  function stamp(o: Observation<unknown>) {
    if (o.value == null) return "Нет замера";
    return (error || o.stale ? "Устарело · " : "") + new Date(o.at).toLocaleTimeString("ru-RU");
  }
  const links = [
    { icon:"route", title:"Пересылка", sub:"Настройки SMS и Telegram", page:"forwarding" },
    { icon:"diagnostics", title:"Диагностика", sub:"Журналы и состояние служб", page:"diagnostics" },
  ];
</script>

<div class="page stack">
  {#if error}<div class="callout err" role="alert"><Icon name="alert" size={17}/><div class="callout-body">{error}</div></div>{/if}
  {#if data}
    <div>
      <h2 class="section-title">Состояние сообщений</h2>
      <div class="tiles">
        {#each [
          { label:"Свободные слоты · NDMS", value:data.ndms.value?.free, source:data.ndms },
          { label:"Занято / всего · SIM", value:data.sim.value, source:data.sim },
          { label:"Очередь пересылки", value:data.queue.value, source:data.queue },
        ] as item}
          <div class="tile">
            <span class="tile-label">{item.label}</span>
            <span class="tile-val mono">{item.value ?? "Нет данных"}</span>
            <span class="hint-text mono">{stamp(item.source)}</span>
          </div>
        {/each}
      </div>
    </div>
    <div class="grid-2">
      <div class="card">
        <div class="card-head"><div><h3 class="card-title"><Icon name="power" size={17}/>Проверка SIM</h3><p class="card-sub">Фоновая служба sms-watch</p></div></div>
        <div class="card-body stack-sm">
          <div class="row-wrap">
            <span class={"pill " + (data.watch.value && !data.watch.stale && !error ? "ok" : "warn")}>
              <span class="dot"></span>{data.watch.value == null ? "Нет данных" : data.watch.value ? "Работает" : "Остановлена"}
            </span>
            <span class="hint-text mono">{stamp(data.watch)}</span>
          </div>
          <div class="row"><a class="btn sm" href="#/diagnostics"><Icon name="diagnostics" size={14}/>Открыть журнал</a></div>
        </div>
      </div>
      <div class="card">
        <div class="card-head"><div><h3 class="card-title"><Icon name="database" size={17}/>Память сообщений</h3><p class="card-sub">Показания роутера и модема</p></div></div>
        <div class="card-body stack-sm">
          <div class="row"><span class="hint-text">Свободно по NDMS</span><span class="spacer"></span><b class="mono">{data.ndms.value?.free ?? "—"} / {data.ndms.value?.total ?? "—"}</b></div>
          <hr class="divider"/>
          <div class="row"><span class="hint-text">Занято по модему</span><span class="spacer"></span><b class="mono">{data.sim.value ?? "—"}</b></div>
        </div>
      </div>
    </div>
  {:else if !error}<div class="row hint-text"><span class="btn-spinner"></span>Читаю показания роутера…</div>{/if}
  <InboxCard recent />
  {#if data}
    <div class="card">
      <div class="card-head noborder"><h3 class="card-title"><Icon name="arrowRight" size={17}/>Дальше</h3></div>
      <div class="card-body" style="padding-top:8px"><div class="grid-2">
        {#each links as q}
          <a class="lrow shortcut" href={"#/" + q.page}>
            <div class="row" style="width:100%"><Icon name={q.icon} size={18} style="color:var(--accent)"/><span class="spacer"></span><Icon name="arrowRight" size={15} style="color:var(--text-faint)"/></div>
            <div><div class="lrow-title">{q.title}</div><div class="hint-text">{q.sub}</div></div>
          </a>
        {/each}
      </div></div>
    </div>
  {/if}
</div>
<style>
  @media (min-width:861px) { .tiles { grid-template-columns:repeat(3,minmax(0,1fr)); } }
  a { text-decoration:none; }
  .shortcut { flex-direction:column; align-items:flex-start; gap:8px; color:inherit; border:1px solid var(--border-soft); }
  .shortcut:hover { border-color:var(--border-strong); }
</style>
