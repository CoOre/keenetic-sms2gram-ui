<script lang="ts">
  import { onMount } from "svelte";
  import { basicSetup } from "codemirror";
  import { EditorState, Compartment } from "@codemirror/state";
  import { EditorView } from "@codemirror/view";
  import { StreamLanguage } from "@codemirror/language";
  import { shell } from "@codemirror/legacy-modes/mode/shell";
  import { python } from "@codemirror/lang-python";

  let {value=$bindable(""),language}:{value?:string;language:string}=$props();
  let host:HTMLDivElement;
  let view:EditorView|undefined;
  const mode=new Compartment();
  const grammar=(lang:string)=>lang==="python"?python():StreamLanguage.define(shell);
  onMount(()=>{
    view=new EditorView({parent:host,state:EditorState.create({doc:value,extensions:[
      basicSetup,mode.of(grammar(language)),EditorView.lineWrapping,
      EditorView.contentAttributes.of({"aria-label":"Код скрипта"}),
      EditorView.updateListener.of(change=>{if(change.docChanged)value=change.state.doc.toString();})
    ]})});
    return ()=>view?.destroy();
  });
  $effect(()=>{
    const lang=language;
    view?.dispatch({effects:mode.reconfigure(grammar(lang))});
  });
  $effect(()=>{
    const source=value;
    if(view && source!==view.state.doc.toString())view.dispatch({changes:{from:0,to:view.state.doc.length,insert:source}});
  });
  export function goToLine(number:number){
    if (!view)return;
    const pos=view.state.doc.line(Math.min(view.state.doc.lines,Math.max(1,number))).from;
    view.dispatch({selection:{anchor:pos},scrollIntoView:true});view.focus();
  }
</script>
<div class="editor" bind:this={host}></div>
<style>
  .editor {border:1px solid var(--border-strong);border-radius:8px;overflow:hidden;background:white;color:#182132}
  .editor :global(.cm-scroller){min-height:12rem;max-height:45vh;overflow:auto}
</style>
