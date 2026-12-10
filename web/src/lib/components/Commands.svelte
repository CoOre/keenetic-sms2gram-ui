<script lang="ts">
  import { onMount, tick } from "svelte";
  import { request } from "../api";
  import Icon from "./Icon.svelte";
  import RebootCommand from "./RebootCommand.svelte";

  type Param = { name: string; kind: "number"|"word"|"choice"; min?: number; max?: number; choices?: string[] };
  type WakeDevice = { name: string; mac: string };
  type Rule = { name: string; kind: "http"|"wol"|"ping"|"script"; scriptId?:string; code?:string; language?:string; maxReplySMS?:number; enabled: boolean; reply: boolean; params: Param[];
    method?: string; url?: string; headers?: Record<string,string>; body?: string; format?: string; mac?: string; devices?: WakeDevice[]; broadcast?: string };
  type Settings = { commands: Rule[]; revision: string };
  type Entry = { at: string; name: string; result: string };
  const shellExample = String.raw`df -Pk /opt | awk 'END {
    if (NR < 2) exit 1
    printf "/opt: свободно %.0f МиБ, занято %s\n", $4 / 1024, $5
}'
`;
  const pythonExample = 'import shutil\nprint(shutil.disk_usage("/opt").free)\n';
  const templates = [
    {id:"script", title:"Свой скрипт", description:"Написать и проверить код на роутере.", icon:"activity"},
    {id:"ping", title:"Проверить доступность узла", description:"Проверить IP-адрес или имя из SMS с роутера.", icon:"activity"},
    {id:"wol", title:"Разбудить компьютер", description:"Отправить Wake-on-LAN в локальную сеть.", icon:"power"},
    {id:"webhook", title:"Вызвать вебхук", description:"Отправить HTTP-запрос на указанный URL.", icon:"link"}
  ] as const;
  type Catalog={languages: Record<string,boolean>; drafts:Record<string,string>};
  type Run={status:string;stdout:string;stderr:string;exitCode:number;durationMs:number;line?:number;parts:string[]|null;truncated:boolean;outputLimited:boolean};
  let catalog=$state<Catalog>({languages:{},drafts:{}});
  let run=$state<Run>(), sms=$state(""), editorRevision="", editor=$state<{goToLine:(n:number)=>void}>();
  const codeEditor=()=>import("./ScriptCode.svelte");
  let editorModule:ReturnType<typeof codeEditor>|undefined=$state();
  async function editScript(id:string){
    busy=true;
    try{
      const data=await request<{rule:Rule;revision:string}>("scripts/"+id);
      open(data.rule,data.rule.name);editorRevision=data.revision;
    } catch(e){error=String(e)}finally{busy=false}
  }
  async function scriptAction(action:"draft"|"check"|"test"|"publish"|"discard"){
    if(!edit || busy)return;
    busy=true; error=notice="";run=undefined;
    try{
      const path="scripts/"+edit.scriptId+"/"+action;
      const body={rule:$state.snapshot(edit),sms,revision:editorRevision};
      if(action==="check" || action==="test"){
        run=await request<Run>(path,"POST",body);
        if(run.line){busy=false;await tick();editor?.goToLine(run.line);}
      }else{
        await request(path,"POST",body);
        await load();
        notice=action==="draft"?"Черновик сохранён":action==="discard"?"Черновик удалён":"Опубликовано";
      }
    }catch(e){error=String(e)}finally{busy=false}
  }
  let settings = $state<Settings>(); let book = $state<import("../types").Directory>();
  let edit = $state<Rule>(), original = $state<string>(), choosing = $state(false);
  let devices = $state<WakeDevice[]>([]);
  let headers = $state<{name:string;value:string}[]>([]);
  let entries = $state<Entry[]>([]), busy = $state(false), error = $state(""), logError = $state(""), notice = $state("");
  let example = $derived(edit ? [edit.name,...edit.params.map(p => p.kind === "choice" ? p.choices?.[0] || "on" : p.kind === "number" ? Math.min(p.max ?? Infinity,Math.max(p.min ?? -Infinity,22)) : "слово")].join(" ") : "");
  async function load(){
    try { settings = await request<Settings>("commands"); book = await request("trusted-numbers"); catalog=await request<Catalog>("scripts"); edit=undefined; choosing=false; error = ""; }
    catch(e){ error = String(e); }
  }
  async function readLog(){
    try { entries=await request<Entry[]>("commands/log"); logError=""; } catch(e){ logError=String(e); }
  }
  onMount(()=>{void load();void readLog();});
  function open(rule:Rule, existing?:string){
    edit=structuredClone($state.snapshot(rule)); original=existing; headers=Object.entries(rule.headers??{}).map(([name,value])=>({name,value}));
    if (edit.kind === "wol") {
      devices = [...(edit.mac ? [{name: "", mac: edit.mac}] : []), ...(edit.devices ?? [])];
      if (!devices.length) devices.push({name: "", mac: ""});
    }
    if(rule.kind==="script"){
      edit.code ??= "";
      editorModule ??= codeEditor();
      run=undefined;
      sms=[rule.name,...rule.params.map(p=>p.choices?.[0]??(p.kind==="number"?String(p.min??1):"слово"))].join(" ");
    }
    choosing=false; notice=error="";
  }
  function create(id: typeof templates[number]["id"]) {
    const defaults = { enabled: !!book?.numbers.some(row => row.commands), reply: false, params: [] };
    if(id==="script"){
      const id=Array.from(crypto.getRandomValues(new Uint8Array(16)),x=>x.toString(16).padStart(2,"0")).join("");
      editorRevision=settings?.revision??"";
      open({...defaults,kind:"script",name:"/disk",enabled:true,reply:true,scriptId:id,language:"sh",maxReplySMS:1,code:shellExample});
    }else if (id === "ping") {
      open({ ...defaults, kind: "ping", name: "/ping", reply: true });
    } else if (id === "wol") {
      open({ ...defaults, kind: "wol", name: "/wake", mac: "", broadcast: "" });
    } else {
      open({ ...defaults, kind: "http", name: "/webhook", method: "POST", url: "", format: "none", body: "" });
    }
  }
  async function persist(commands:Rule[]){
    if (!settings || busy) return false;
    busy=true; error=notice="";
    try {
      settings=await request<Settings>("commands","PUT",{revision:settings.revision,commands});
      catalog=await request<Catalog>("scripts"); notice="Сохранено"; return true;
    } catch(e){error=String(e);return false;} finally{busy=false;}
  }
  async function save(){
    if(!edit || !settings)return;
    if(edit.kind==="script"){await scriptAction("publish");return;}
    const updated=$state.snapshot(edit);
    if (updated.kind === "wol") {
      const names = devices.map(device => device.name.trim().toLowerCase());
      if (new Set(names).size !== names.length) {
        error = "У каждого устройства должно быть своё имя. Пустое имя можно оставить только у одного устройства.";
        return;
      }
      updated.mac = devices.find(device => !device.name.trim())?.mac.trim();
      updated.devices = devices.filter(device => device.name.trim()).map(device => ({
        name: device.name.trim(), mac: device.mac.trim()
      }));
    }
    if(updated.kind==="http"){
      const seen=new Set<string>();
      for(const h of headers){const key=h.name.trim().toLowerCase();if(!key||seen.has(key)){error="Укажите уникальные имена заголовков";return;}seen.add(key);}
      updated.headers=Object.fromEntries(headers.map(h=>[h.name.trim(),h.value]));
    }
    const rules= original ? settings.commands.map(c=>c.name===original?updated:c) : [...settings.commands,updated];
    if(await persist(rules))edit=undefined;
  }
  async function remove(rule:Rule){
    if(settings && confirm("Удалить команду "+rule.name+"?"))await persist(settings.commands.filter(c=>c.name!==rule.name));
  }
</script>

<div class="page stack">
  {#if error}<div class="callout err" role="alert">{error} <button class="btn sm" onclick={load}>Перечитать</button></div>{/if}
  {#if notice}<div class="callout ok" role="status">{notice}</div>{/if}
  {#if settings}
    {#if !edit && !choosing}
      {#if !book?.numbers.some(row => row.commands)}<p class="hint-text">Право отправлять команды можно выдать в разделе <a href="#/trusted-numbers">Доверенные номера</a>.</p>{/if}
      <section class="card"><div class="card-head"><h2 class="card-title">Мои команды</h2><button class="btn primary" disabled={busy} onclick={()=>{choosing=true;notice="";}}><Icon name="plus"/>Создать команду</button></div>
        <div class="card-body stack-sm">
          {#each Object.entries(catalog.drafts).filter(([id])=>!settings?.commands.some(c=>c.scriptId===id)) as [id,name]}
            <div class="lrow"><b class="lrow-main mono">{name || "Новый скрипт"}</b>Черновик<button class="btn sm" disabled={busy} onclick={()=>editScript(id)}>Открыть</button></div>
          {/each}
          {#each settings.commands as rule (rule.name)}
            <div class="lrow row-wrap"><div class="lrow-main"><b class="mono">{rule.name}</b><div class="lrow-meta">{rule.kind==="script"?(rule.language+(catalog.drafts[rule.scriptId!]?" · есть черновик":"")):rule.kind==="ping"?"Ping":rule.kind==="wol"?"Wake-on-LAN":"HTTP "+rule.method}{rule.reply?" · ответ по SMS":""}</div></div>
              <button class="btn sm" role="switch" aria-checked={rule.enabled} aria-label={"Активность "+rule.name} disabled={busy} onclick={()=>settings && persist(settings.commands.map(c=>c.name===rule.name?{...c,enabled:!c.enabled}:c))}>{rule.enabled?"Включена":"Выключена"}</button>
              <button class="btn sm" disabled={busy} onclick={()=>rule.kind==="script"?editScript(rule.scriptId!):open(rule,rule.name)}>Изменить</button>
              <button class="btn sm icon" aria-label={"Удалить "+rule.name} disabled={busy} onclick={()=>remove(rule)}><Icon name="trash"/></button></div>
          {:else}{#if !Object.keys(catalog.drafts).length}<p class="hint-text">Команд пока нет. Создайте первую из шаблона.</p>{/if}{/each}
        </div></section>
      <RebootCommand allowed={!!book?.numbers.some(row => row.reboot)}/>
      <section class="card"><div class="card-head"><h2 class="card-title"><Icon name="history"/>Журнал команд</h2><button class="btn sm" onclick={readLog}>Обновить</button></div><div class="card-body stack-sm">
        {#if logError}<div role="alert">{logError}</div>{:else}{#each entries as row}<div class="lrow row-wrap"><time class="hint-text">{new Date(row.at).toLocaleString("ru-RU")}</time><b class="mono">{row.name}</b><span>{row.result}</span></div>{:else}<span class="hint-text">Запусков пока нет.</span>{/each}{/if}</div></section>
    {:else if choosing}
      <section class="card"><div class="card-head"><h2 class="card-title">Выберите шаблон</h2><button class="btn sm" onclick={()=>choosing=false}>Отмена</button></div>
        <div class="card-body stack-sm">{#each templates as t}<button class="lrow template" onclick={()=>create(t.id)}><Icon name={t.icon}/><span><b>{t.title}</b><br/><span class="hint-text">{t.description}</span></span></button>{/each}</div></section>
    {:else if edit}
      <form class="card" onsubmit={e=>{e.preventDefault();void save();}}>
        <div class="card-head"><h2 class="card-title">{original?"Изменить команду":"Новая команда"}</h2></div>
        <fieldset class="card-body stack" disabled={busy} oninput={()=>{run=undefined}}>
          <label class="field">Текст команды<input class="input mono" required pattern={"/[a-z][a-z0-9_]{0,31}"} placeholder="/temperature" bind:value={edit.name}/></label>
          {#if edit.kind==="wol"}
            <div class="stack-sm">
              <h3 class="card-title">Устройства</h3>
              <span class="hint-text">Имя указывается в SMS после команды. Оставьте его пустым у устройства, которое нужно будить командой без аргумента.</span>
              {#each devices as device, i}
                <div class="param">
                  <label class="field">Имя в SMS<input class="input mono" placeholder={i === 0 ? "pc" : "NAS"} maxlength="32" bind:value={device.name}/></label>
                  <label class="field">MAC-адрес<input class="input mono" required placeholder="00:11:22:33:44:55" bind:value={device.mac}/></label>
                  <button class="btn sm" type="button" disabled={devices.length === 1} onclick={() => devices.splice(i, 1)}>Убрать</button>
                </div>
              {/each}
              <div><button class="btn sm" type="button" onclick={() => devices.push({name: "", mac: ""})}>Добавить устройство</button></div>
            </div>
            <label class="field">Широковещательный IPv4-адрес<input class="input mono" required placeholder="192.168.1.255" bind:value={edit.broadcast}/></label>
          {:else if edit.kind==="http" || edit.kind==="script"}
            <div class="stack-sm"><h3 class="card-title">Параметры SMS</h3>
            {#each edit.params as p,i}<div class="param">
              <label class="field">Имя<input class="input" required bind:value={p.name} placeholder="value"/></label>
              <label class="field">Тип<select class="select" bind:value={p.kind}><option value="number">Число</option><option value="word">Слово</option><option value="choice">Из списка</option></select></label>
              {#if p.kind==="number"}<label class="field">Минимум<input class="input" type="number" step="any" bind:value={p.min}/></label><label class="field">Максимум<input class="input" type="number" step="any" bind:value={p.max}/></label>
              {:else if p.kind==="choice"}<label class="field">Варианты через запятую<input class="input" required value={p.choices?.join(",")??""} oninput={e=>p.choices=e.currentTarget.value.split(",").map(s=>s.trim())}/></label>{/if}
              <button type="button" class="btn sm" onclick={()=>edit?.params.splice(i,1)}>Убрать</button></div>{/each}
              <div><button type="button" class="btn sm" onclick={()=>edit?.params.push({name:"",kind:"word"})}>Добавить параметр</button></div>
            </div>
            {#if edit.kind==="script"}
              <label class="field">Язык<select class="select" value={edit.language} onchange={event=>{
                if(!edit)return;
                const lang=event.currentTarget.value;
                if(edit.code===shellExample || edit.code===pythonExample)edit.code=lang==="python"?pythonExample:shellExample;
                edit.language=lang;run=undefined;
              }}>
                {#each ["sh","bash","python"] as lang}<option value={lang}>{lang==="python"?"Python 3":lang} · {catalog.languages[lang]?"доступен":"не установлен"}</option>{/each}
              </select></label>
              {#if !catalog.languages[edit.language!]}<span class="hint-text">Требуется пакет Entware {edit.language==="python"?"python3":edit.language==="sh"?"busybox":"bash"}.</span>{/if}
              {#if editorModule}{#await editorModule}<p>Загрузка редактора…</p>{:then mod}
                <div inert={busy}><mod.default bind:this={editor} bind:value={edit.code} language={edit.language!}/></div>
              {:catch reason}<p role="alert">{String(reason)}</p>{/await}{/if}
              <label class="field">Тестовая SMS<input class="input mono" bind:value={sms}/></label>
              <span class="hint-text">Пробный запуск выполнит код на роутере. Ответ появится здесь.</span>
              <div class="row-wrap"><button type="button" class="btn" onclick={()=>scriptAction("check")}>Проверить синтаксис</button>
              <button type="button" class="btn" onclick={()=>scriptAction("test")}>Запустить на роутере</button></div>
              {#if run}<section class="stack-sm" aria-live="polite"><b>{run.status} · {run.durationMs} мс · код {run.exitCode}</b>
                {#if run.stdout}<div>stdout<pre>{run.stdout}</pre></div>{/if}
                {#if run.stderr}<div>stderr<pre>{run.stderr}</pre></div>{/if}
                {#if run.outputLimited}<span>Вывод ограничен 8 КиБ</span>{/if}
                {#if run.parts?.length}<b>Предпросмотр · {run.parts.length} SMS{run.truncated?" · ответ сокращён":""}</b>
                {#each run.parts as part,i}<div>SMS {i+1}<pre>{part}</pre></div>{/each}{/if}
              </section>{/if}
            {:else}
            <label class="field">Метод<select class="select" bind:value={edit.method}>{#each ["GET","POST","PUT","PATCH","DELETE"] as method}<option>{method}</option>{/each}</select></label>
            <label class="field">URL с параметрами запроса<input class="input mono" required placeholder="https://example.com/webhook" bind:value={edit.url}/></label>
            <span class="hint-text">В пути, значении query-параметра или теле используйте {"{{value}}"} для подстановки параметра с именем value.</span>
            {#each headers as h,i}<div class="param"><label class="field">Заголовок<input class="input" required bind:value={h.name}/></label><label class="field">Значение<input class="input" type="password" autocomplete="off" bind:value={h.value}/></label><button class="btn sm" type="button" onclick={()=>headers.splice(i,1)}>Убрать</button></div>{/each}
            <div><button class="btn sm" type="button" onclick={()=>headers.push({name:"",value:""})}>Добавить заголовок</button></div>
            <label class="field">Тело запроса<select class="select" bind:value={edit.format}><option value="none">Без тела</option><option value="json">JSON</option><option value="text">Текст</option></select></label>
            {#if edit.format!=="none"}<label class="field">Содержимое<textarea class="textarea mono" rows="4" placeholder={edit.format==="json"? '{"temperature":"{{value}}"}':""} bind:value={edit.body}></textarea></label>{/if}
            {/if}
          {/if}
          <div class="callout"><div class="stack-sm"><span>Пример SMS</span>
            {#if edit.kind === "wol"}
              {#each devices as device}<b class="mono">{[edit.name, device.name.trim()].filter(Boolean).join(" ")}</b>{/each}
            {:else if edit.kind === "ping"}
              <b class="mono">{edit.name} 192.168.1.10</b><b class="mono">{edit.name} example.org</b>
            {:else}<b class="mono">{example || "/команда"}</b>{/if}
          </div></div>
          <label><input type="checkbox" bind:checked={edit.enabled}/> Включить команду</label>
          <label><input type="checkbox" bind:checked={edit.reply}/> Ответить по SMS о результате</label>
          {#if edit.kind==="script"}
            {#if !book?.numbers.some(n=>n.scripts)}<span class="hint-text">Для запуска по SMS выдайте номеру право "Запускать скрипты".</span>{/if}
            {#if edit.reply}<label class="field">Максимум SMS в ответе<input class="input" type="number" min="1" max="128" required bind:value={edit.maxReplySMS}/></label>{/if}
          {/if}
          <div class="row-wrap"><button class="btn primary">{edit.kind==="script"?"Опубликовать":"Сохранить команду"}</button>
          {#if edit.kind==="script"}<button type="button" class="btn" onclick={()=>scriptAction("draft")}>Сохранить черновик</button>
          {#if edit.scriptId! in catalog.drafts}<button type="button" class="btn" onclick={()=>confirm("Удалить сохранённый черновик?") && scriptAction("discard")}>Удалить черновик</button>{/if}{/if}<button type="button" class="btn" onclick={()=>{edit=undefined;error="";}}>Отмена</button></div>
        </fieldset>
      </form>
    {/if}
  {:else if !error}<span class="hint-text">Загрузка команд…</span>{/if}
</div>

<style>
  pre {white-space:pre-wrap;overflow-wrap:anywhere;}
  fieldset {border:0;margin:0;min-width:0}
  .card-head {flex-wrap:wrap;justify-content:space-between;gap:12px}
  .row-wrap {align-items:end}
  .template {color:inherit;text-align:left;cursor:pointer}
  .param {display:flex;align-items:end;gap:8px;flex-wrap:wrap}
  .param .field {flex:1 1 105px}
</style>
