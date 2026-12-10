<script lang="ts">
  import { onMount } from "svelte";
  import { request } from "../api";
  import Icon from "./Icon.svelte";

  type Message = { id: string; from: string; timestamp: string; parts: number; text?: string };
  let { recent = false }: { recent?: boolean } = $props();
  let rows = $state<Message[]>([]);
  let loading = $state(true);
  let error = $state("");

  onMount(async () => {
    try {
      rows = await request<Message[]>("messages?include=text" + (recent ? "&limit=3" : ""));
    } catch (e) {
      error = e instanceof Error ? e.message : String(e);
    } finally {
      loading = false;
    }
  });
</script>

<section class="card">
  <div class="card-head">
    <h3 class="card-title"><Icon name="list" size={17}/>{recent ? "Последние входящие" : "Входящие"}</h3>
    <div class="card-head-actions">
      {#if recent}<a class="btn sm" href="#/messages">Все входящие <Icon name="arrowRight" size={14}/></a>
      {:else if !loading && !error}<span class="pill mono">{rows.length}</span>{/if}
    </div>
  </div>
  <div class="card-body">
    {#if loading}<p class="hint-text">Загрузка сообщений…</p>
    {:else if error}<div class="callout err" role="alert"><Icon name="alert" size={17}/>{error}</div>
    {:else if !rows.length}<p class="hint-text">Входящих сообщений пока нет.</p>
    {:else}
      <ul class="inbox">
        {#each rows as row (row.id)}
          <li>
            <div class="metadata">
              <strong>{row.from || "Неизвестный отправитель"}</strong>
              <span class="hint-text">{row.timestamp}{#if row.parts > 1} · Частей: {row.parts}{/if}</span>
            </div>
            <p class="sms-text" class:empty-text={!row.text}>{row.text || "Без текста"}</p>
          </li>
        {/each}
      </ul>
    {/if}
  </div>
</section>
<style>
  .inbox { list-style:none; margin:0; padding:0; }
  li + li { border-top:1px solid var(--border-soft); margin-top:12px; padding-top:12px; }
  .metadata { display:flex; flex-wrap:wrap; align-items:baseline; gap:4px 12px; overflow-wrap:anywhere; }
  .sms-text { margin:5px 0 0; white-space:pre-wrap; overflow-wrap:anywhere; }
  .empty-text { color:var(--text-faint); }
  a { text-decoration:none; }
</style>
