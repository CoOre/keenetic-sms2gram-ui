<script lang="ts">
  import { onMount } from "svelte";
  import { request } from "../api";
  import type { Overview } from "../types";
  import Icon from "./Icon.svelte";
  import ScreenOverview from "./ScreenOverview.svelte";
  import InboxCard from "./InboxCard.svelte";
  import TrustedNumbers from "./TrustedNumbers.svelte";
  import Commands from "./Commands.svelte";
  import Forwarding from "./Forwarding.svelte";
  import ScreenDiagnostics from "./ScreenDiagnostics.svelte";
  import ScreenUpdates from "./ScreenUpdates.svelte";
  import ScreenSecurity from "./ScreenSecurity.svelte";

  let { version, onLogout }: { version: string; onLogout: () => void } = $props();

  const groups = [
    { name: "Управление", pages: [
      { id: "overview", label: "Обзор", sub: "Последние SMS и состояние служб", icon: "overview" },
      { id: "messages", label: "Входящие", sub: "Сообщения в списке NDMS", icon: "list" },
      { id: "forwarding", label: "Пересылка", sub: "Каналы и правила обработки SMS", icon: "route" },
      { id: "trusted-numbers", label: "Доверенные номера", sub: "Получатели SMS и права на команды", icon: "shield" },
      { id: "commands", label: "SMS-команды", sub: "Действия по SMS с доверенного номера", icon: "connections" },
      { id: "diagnostics", label: "Диагностика", sub: "Загрузка роутера и журналы обработчиков", icon: "diagnostics" },
    ]},
    { name: "Система", pages: [
      { id: "updates", label: "Обновления", sub: "Версия панели и новые выпуски", icon: "download" },
      { id: "security", label: "Безопасность", sub: "Пароль и сессия", icon: "shield" },
    ]},
  ];
  const pages = groups.flatMap(group => group.pages);
  function currentPage() {
    return pages.find(p => p.id === location.hash.replace(/^#\/?/, "")) ?? pages[0];
  }
  let page = $state(currentPage());
  let sidebarOpen = $state(false);
  let overview = $state<Overview | null>(null);
  let error = $state("");
  let refreshing = $state(false);
  let refreshKey = $state(0);
  let clock = $state(new Date());
  let scroller: HTMLDivElement;
  const watch = $derived(overview?.watch);
  const known = $derived(!error && watch?.value != null && !watch.stale);
  const status = $derived(known ? (watch?.value ? "Проверка SIM активна" : "Проверка SIM остановлена") : "Статус SIM неизвестен");
  async function refresh(remount = true) {
    if (refreshing) return;
    refreshing = true;
    try {
      overview = await request<Overview>("overview");
      error = "";
    } catch (e) { error = String(e); }
    finally { refreshing = false; }
    if (remount) refreshKey++;
  }
  function navigate() {
    page = currentPage();
    sidebarOpen = false;
    if (scroller) scroller.scrollTop = 0;
  }
  onMount(() => {
    void refresh(false);
    const timer = setInterval(() => clock = new Date(), 30000);
    window.addEventListener("hashchange", navigate);
    return () => { clearInterval(timer); window.removeEventListener("hashchange", navigate); };
  });
</script>

<div class="app">
  {#if sidebarOpen}
    <button class="scrim-mob" aria-label="Закрыть меню" onclick={() => sidebarOpen = false}></button>
  {/if}
  <aside class={"sidebar" + (sidebarOpen ? " open" : "")}>
    <div class="sb-brand">
      <div class="sb-mark"><Icon name="box" size={18} /></div>
      <div class="sb-brand-text"><b>sms2gram-ui</b><span>Keenetic</span></div>
    </div>
    <a class="sb-status" href="#/overview" onclick={() => sidebarOpen = false}>
      <span class={"dot " + (known && watch?.value ? "live" : "warn")}></span>
      <div class="sb-status-text"><b>{status}</b><span class="mono">sms-watch</span></div>
    </a>
    <nav class="sb-nav" aria-label="Разделы панели">
      {#each groups as group}
        <div class="sb-nav-label">{group.name}</div>
        {#each group.pages as p}
          <a class="nav-item" class:active={page.id === p.id} href={"#/" + p.id}
            aria-current={page.id === p.id ? "page" : undefined} onclick={() => sidebarOpen = false}>
            <Icon name={p.icon} size={17} />{p.label}
            {#if p.id === "messages" && overview?.ndms.value && !overview.ndms.stale && !error}
              <span class="badge neutral">{overview.ndms.value.count}</span>
            {/if}
          </a>
        {/each}
      {/each}
    </nav>
    <div class="sb-foot">
      <div class="sb-avatar">AD</div>
      <div class="sb-foot-text"><b>admin</b><span>LAN · {location.hostname}</span></div>
      <button class="btn sm ghost icon" title="Выйти" aria-label="Выйти" onclick={onLogout}><Icon name="logout" size={16} /></button>
    </div>
  </aside>

  <div class="main">
    <header class="topbar">
      <button class="btn ghost icon menu-btn" aria-label="Открыть меню" onclick={() => sidebarOpen = true}><Icon name="menu" size={18} /></button>
      <div style="min-width:0"><h1>{page.label}</h1><div class="crumb-sub">{page.sub}</div></div>
      <span class="topbar-spacer"></span>
      <span class="topbar-meta"><Icon name="clock" size={13} />{clock.toLocaleTimeString("ru-RU", { hour:"2-digit", minute:"2-digit" })}</span>
      {#if ["overview","messages","diagnostics"].includes(page.id)}
        <button class="btn sm" disabled={refreshing} onclick={() => refresh()}>
          {#if refreshing}<span class="btn-spinner"></span>{:else}<Icon name="refresh" size={14} />{/if}Обновить
        </button>
      {/if}
    </header>
    <div class="scroll" bind:this={scroller}>
      {#key refreshKey}
        {#if page.id === "overview"}<ScreenOverview data={overview} {error} />
        {:else if page.id === "messages"}<div class="page stack"><InboxCard /></div>
        {:else if page.id === "forwarding"}<Forwarding />
        {:else if page.id === "trusted-numbers"}<TrustedNumbers />
        {:else if page.id === "commands"}<Commands />
        {:else if page.id === "diagnostics"}<ScreenDiagnostics />
        {:else if page.id === "updates"}<ScreenUpdates {version} />
        {:else}<ScreenSecurity {onLogout} />{/if}
      {/key}
    </div>
  </div>
</div>

<style>
  .sidebar a { text-decoration: none; }
  .sb-status { color: inherit; }
  @media(max-width: 500px) { .topbar-meta { display: none; } }
</style>
