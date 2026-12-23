"use strict";
function base64(text) {
  const bytes=new TextEncoder().encode(text);
  let raw="";
  for(let i=0;i<bytes.length;i+=8192)raw+=String.fromCharCode(...bytes.subarray(i,i+8192));
  return btoa(raw);
}
function management(original) {
  if(!writable)return;
  const body=modal("Manage"), t=selected, group=$("groupList").value;
  const choices={create:"Create topic"};
  if(t)Object.assign(choices,{produce:"Produce",configure:"Edit config",expand:"Add partitions","acl-add":"Add ACL","acl-remove":"Remove ACL",delete:"Delete topic"});
  if(group){choices["delete-group"]="Delete group";if(t)choices.reset="Reset offset";}
  const select=node("select","");
  // What cannot be undone stands apart, and its button is red.
  const fatal=["delete","delete-group","reset","acl-remove"];
  for(const [label,keep] of [["Change",k=>!fatal.includes(k)],["Destructive",k=>fatal.includes(k)]]){
    const group=node("optgroup","");group.label=T(label);
    for(const [key,title] of Object.entries(choices))if(keep(key))group.append(new Option(T(title),key));
    if(group.childElementCount)select.append(group);
  }
  select.setAttribute("aria-label",T("Operation"));select.value="create";
  if(original)select.value="produce";
  const form=node("form","");
  const summary=node("dl","");summary.className="target";
  body.append(select,summary,form);
  function build(){
    form.replaceChildren();
    const op=select.value;
    // Only what this change touches.
    summary.replaceChildren();
    for(const [k,v] of [["Cluster",cluster],["Topic",!["create","delete-group"].includes(op)&&t?.Name],["Group",["reset","delete-group"].includes(op)&&group]])
      if(v)summary.append(node("dt",T(k)),node("dd",v));
    const fields={};
    function field(k,label,value="",type="text"){
      const l=node("label",T(label));
      const el=node(type==="textarea"?"textarea":"input","");
      if(type!=="textarea")el.type=type;
      if(type==="checkbox")el.checked=!!value;else el.value=value;
      el.autocomplete="off";el.spellcheck=false;l.append(el);form.append(l);
      fields[k]=el;
      return el;
    }
    if(op==="create"){
      field("Topic","Topic name");field("Partitions","Partition count","1","number");field("Replicas","Replication factor","1","number");
    }
    if(op==="expand")field("Partitions","New total",t.Partitions.length+1,"number");
    if(op==="configure"){
      field("Config","Configuration","retention.ms");field("Setting","Value");
      form.append(action("Topic settings",()=>inspect("config")));
    }
    if(op==="reset"||op==="produce"){
      field("Partition","Partition",original?.Partition??$("partition").value,"number");
    }
    if(op==="reset")field("Offset","Offset");
    if(op==="produce"){
      // Existing bytes start in Base64. Editing the text view is opt-in.
      const binary=field("binary","Base64",!!original,"checkbox");
      field("noKey","Null key",original?.Key==null,"checkbox");
      field("Key","Key",original?.Key??"");
      field("noValue","Null value",!!original&&original.Value===null,"checkbox");
      field("Value","Value",original?.Value??"","textarea");
      field("Headers","Headers · JSON / Base64",JSON.stringify(original?.Headers||[]),"textarea");
      binary.onchange=()=>{
        try{
          const inputs=[fields.Key,fields.Value];
          const converted=inputs.map(el=>binary.checked?base64(el.value):new TextDecoder("utf-8",{fatal:true,ignoreBOM:true}).decode(Uint8Array.from(atob(el.value),c=>c.charCodeAt(0))));
          inputs.forEach((el,i)=>el.value=converted[i]);
        }catch(e){binary.checked=!binary.checked;error.textContent=e.message;}
      };
    }
    if(op.startsWith("acl-")){
      field("Principal","Principal","User:");field("Host","Host","*");
      field("Permission","Permission","ALLOW");field("Operation","READ / WRITE / DESCRIBE","READ");
      form.append(action("Show ACLs",()=>inspect("acl")));
    }
    const details=node("pre","");
    async function inspect(view){
      try{details.textContent=JSON.stringify(await apiGet(topicPath(t,view)),null,2);}
      catch(e){details.textContent=e.message;}
    }
    const warning=node("p",turkish?"İşlem doğrudan Kafka’ya uygulanır. Veri veya erişim kaybı olabilir.":"Changes apply immediately. Data or access may be lost.");
    warning.className="warning";
    form.append(details,warning);
    const confirm=field("Confirm","Type to confirm"),wanted=node("code","");
    confirm.before(wanted);
    const submit=node("button",T(choices[op]));submit.type="submit";submit.classList.toggle("danger",fatal.includes(op));
    const error=node("pre","");error.className="error";
    form.append(submit,error);
    function phrase(){
      let target=fields.Topic?.value??t?.Name;
      if(op==="delete-group")target=group;
      if(op==="reset")target=group+"/"+t.Name+"/"+fields.Partition.value;
      return op+" "+target;
    }
    function check(){
      wanted.textContent=phrase();
      submit.disabled=confirm.value!==phrase();
    }
    form.oninput=e=>{if(e.target!==confirm)confirm.value="";check();};
    check();
    form.onsubmit=async e=>{
      e.preventDefault();
      if(confirm.value!==phrase()||submit.disabled)return;
      const c={Action:op,Cluster:cluster,Topic:t?.Name,ID:t?.ID,Group:group,Confirm:confirm.value};
      try{
        for(const [key,el] of Object.entries(fields)){
          if(el.type==="checkbox")continue;
          if(el.type==="number"){if(!el.value||!Number.isInteger(Number(el.value)))throw Error("Integer required");c[key]=Number(el.value);}
          else if(key==="Headers")c.Headers=JSON.parse(el.value);
          else if(key==="Key"||key==="Value")c[key]=fields["no"+key].checked?null:fields.binary.checked?el.value:base64(el.value);
          else c[key]=el.value;
        }
        submit.disabled=true;select.disabled=true;confirm.value="";
        const response=await fetch("manage",{method:"POST",headers:{"Content-Type":"application/json","X-Rihtim-Change":"confirm"},body:JSON.stringify(c)});
        if(!response.ok)throw Error(await response.text());
        const result=await response.json();
        body.replaceChildren(node("h2","✓ "+result.result));
        refresh();
      }catch(e){
        error.textContent=e.message+"\n"+(turkish?"Yeniden denemeden önce Kafka durumunu kontrol et.":"Check Kafka state before retrying.");
      }finally{select.disabled=false;check();}
    };
  }
  select.onchange=build;build();
}
$("manage").onclick=()=>management();
