'use strict';
const $=s=>document.querySelector(s), app=$('#app'), nav=$('#nav');
let status={},csrf='',model=null,selected='',dirty=false,search='',viewEpoch=0,editVersion=0,saveRequest=null;
function el(tag,props={},...children){const n=document.createElement(tag);for(const [k,v] of Object.entries(props)){if(k==='class')n.className=v;else if(k==='text')n.textContent=v;else if(k.startsWith('on'))n.addEventListener(k.slice(2),v);else if(k==='checked'||k==='disabled'||k==='value')n[k]=v;else if(v!==undefined)n.setAttribute(k,v)}for(const c of children.flat(Infinity)){if(c!==null&&c!==undefined)n.append(c instanceof Node?c:document.createTextNode(String(c)))}return n}
function button(text,fn,primary=false){return el('button',{type:'button',class:primary?'primary':'',onclick:fn},text)}
function field(label,value,fn,opts={}){return el('label',{class:'field'},el('span',{},label),el('input',{value:value||'',oninput:e=>fn(e.target.value),...opts}))}
function check(label,checked,fn,disabled=false){return el('label',{class:'check'},el('input',{type:'checkbox',checked,disabled,onchange:e=>fn(e.target.checked)}),label)}
function select(label,value,choices,fn){const s=el('select',{onchange:e=>fn(e.target.value)},choices.map(([v,l])=>el('option',{value:v},l)));s.value=value;return el('label',{class:'field'},el('span',{},label),s)}
async function api(path,method='GET',data){const r=await fetch('/api/'+path,{method,headers:{'X-Dashboard-Request':'1','X-CSRF-Token':csrf,...(data!==undefined?{'Content-Type':'application/json'}:{})},...(data!==undefined?{body:JSON.stringify(data)}:{})});const j=await r.json();if(!r.ok)throw Error(j.error||r.statusText);return j}
function notice(message,bad=false){const n=$('#notice');if(n){n.textContent=message;n.classList.toggle('warn',bad)}}
function updateSaveButton() {
  const save = $('#save');
  if (save) save.disabled = !dirty || Boolean(saveRequest);
}

function change() {
  dirty = true;
  editVersion++;
  updateSaveButton();
  notice('Unsaved changes');
}

async function saveSettings() {
  if (!dirty || saveRequest) return;
  const editedModel = model;
  const submittedVersion = editVersion;
  saveRequest = api('settings', 'PUT', editedModel.settings);
  updateSaveButton();
  try {
    await saveRequest;
    if (model !== editedModel) return;
    if (editVersion === submittedVersion) {
      dirty = false;
      notice('Settings saved successfully');
    }
  } catch (error) {
    if (model === editedModel) notice(error.message, true);
  } finally {
    saveRequest = null;
    updateSaveButton();
  }
}
function address(e){return e.ip+':'+e.port}
function endpointLink(e,paths={}){const label=address(e);if(!['http','https'].includes(e.scheme)||e.protocol!=='tcp')return el('code',{},label+'/'+e.protocol);return el('a',{href:e.scheme+'://'+label+(paths[e.key]||''),target:'_blank',rel:'noopener noreferrer'},e.scheme+'://'+label+(paths[e.key]||''))}
function endpointRow(e,paths){return el('div',{class:'endpoint'},endpointLink(e,paths),el('span',{class:'tag'},e.kind),e.target!==e.port?el('small',{},'→ '+e.target+'/'+e.protocol):null)}
function theme(t){document.documentElement.dataset.theme=t||'auto'}
function setNav(){nav.replaceChildren(button('Dashboard',()=>go('dashboard')));if(status.authenticated)nav.append(button('Administration',()=>go('admin')),button('Sign out',async()=>{if(dirty&&!confirm('Discard unsaved changes?'))return;try{await api('logout','POST',{});dirty=false;model=null;await boot()}catch(e){alert(e.message)}}));else if(status.configured&&status.public)nav.append(button('Admin sign in',()=>go('login')))}
function go(page) {
  if (location.hash === '#' + page) route();
  else location.hash = page;
}
function authForm(setup) {
  const username = el('input', {required:'', autocomplete:'username', maxlength:'100'});
  const password = el('input', {
    type:'password', required:'', autocomplete:setup ? 'new-password' : 'current-password',
    ...(setup ? {minlength:'12'} : {})
  });
  const submit = el('button', {type:'submit', class:'primary'}, setup ? 'Create administrator' : 'Sign in');
  const form = el('form', {class:'panel auth', onsubmit:async event => {
    event.preventDefault();
    submit.disabled = true;
    try {
      const session = await api(setup ? 'setup' : 'login', 'POST', {
        username:username.value, password:password.value
      });
      csrf = session.csrf;
      await boot();
      go('dashboard');
    } catch (error) {
      notice(error.message, true);
    } finally {
      submit.disabled = false;
    }
  }},
  el('h1', {}, setup ? 'First-time setup' : 'Administrator sign in'),
  setup ? el('p', {class:'muted'}, 'Choose a password of at least 12 characters.') : null,
  el('label', {class:'field'}, el('span', {}, 'Username'), username),
  el('label', {class:'field'}, el('span', {}, 'Password'), password),
  submit, el('div', {id:'notice', class:'notice'}));
  app.replaceChildren(form);
}
async function renderDashboard(epoch){const d=await api('dashboard');if(epoch!==viewEpoch)return;theme(d.theme);$('#brand').textContent='▦ '+d.title;const content=el('div');function cards(){content.replaceChildren();const groups=new Map();for(const s of d.services){if(!s.name.toLowerCase().includes(search.toLowerCase())&&!s.endpoints.some(e=>address(e).includes(search)))continue;const g=s.category||'Services';if(!groups.has(g))groups.set(g,[]);groups.get(g).push(s)}if(!groups.size)content.append(el('div',{class:'panel muted'},'No matching visible services.'));for(const [name,items] of groups){content.append(el('h2',{},name));const grid=el('div',{class:'grid'});for(const s of items){const primary=s.endpoints.find(e=>e.key===s.default),rest=s.endpoints.filter(e=>e.key!==s.default);const card=el('article',{class:'service'},el('h3',{},s.icon?s.icon+' ':'',primary&&['http','https'].includes(primary.scheme)&&primary.protocol==='tcp'?el('a',{href:primary.scheme+'://'+address(primary)+(s.paths[primary.key]||''),target:'_blank',rel:'noopener noreferrer'},s.name):s.name),el('div',{class:'status '+(s.state==='running'?'running':'')},'● '+s.state+(s.health?' · '+s.health:'')));if(primary)card.append(el('div',{class:'default'},el('small',{},'Default endpoint'),endpointRow(primary,s.paths)));else card.append(el('p',{class:'muted'},'No visible endpoints'));for(const e of rest)card.append(endpointRow(e,s.paths));grid.append(card)}content.append(grid,el('div',{class:'section'}))}}cards();app.replaceChildren(el('div',{class:'row toolbar'},el('div',{},el('h1',{},d.title),el('p',{class:d.stale?'warn':'muted'},d.stale?'Discovery snapshot is missing or stale.':'Discovered '+new Date(d.updated).toLocaleString()+' · '+d.services.length+' visible containers')),el('div',{class:'spacer'}),el('input',{placeholder:'Search services or addresses',value:search,oninput:e=>{search=e.target.value;cards()}}),button('Refresh',()=>route())),content,el('p',{class:'muted'},'Endpoints are discovered candidates, not verified reachable services. Internal and host-local addresses may not work from your browser.'))}
function pref(c){const all=model.settings.containers;const p=all[c.identity]||(all[c.identity]={});for(const k of ['ips','ports','endpoints','schemes','paths'])p[k]??={};return p}
function hidden(e,p){return !!(model.settings.globalIps[e.ip]||p.ips[e.ip]||p.ports[e.port+'/'+e.protocol]||p.ports[e.target+'/'+e.protocol]||p.endpoints[e.key])}
function setVisibility(rules, keys, show) {
  for (const key of keys) {
    if (show) delete rules[key];
    else rules[key] = true;
  }
  change();
}
function visibilityActions(name, rules, keys) {
  const action = show => {
    const label = show ? 'Select all' : 'Deselect all';
    return el('button', {
      type:'button', 'aria-label':label+' '+name,
      disabled:keys.every(key => (!rules[key]) === show),
      onclick:() => {
        setVisibility(rules, keys, show);
        adminUI();
      }
    }, label);
  };
  return el('div', {class:'row visibility-actions'}, action(true), action(false));
}
function parseCustomAddress(value) {
  const input = value.trim();
  if (!input || /[\s/:\\@?#%]/.test(input)) return '';
  try {
    const name = new URL('http://' + input).hostname.replace(/\.$/, '');
    const label = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;
    return name !== '0.0.0.0' && name.length <= 253 && name.split('.').every(part => label.test(part)) ? name : '';
  } catch {
    return '';
  }
}
function customAddressForm(ips, add) {
  const error = el('p', {id:'custom-address-error', class:'warn custom-address-error', role:'alert'});
  const input = el('input', {id:'custom-address', required:'', maxlength:'255', autocomplete:'off',
    'aria-describedby':error.id, oninput:() => {
      input.removeAttribute('aria-invalid');
      error.textContent = '';
    }});
  return el('form', {class:'custom-address-form', onsubmit:event => {
    event.preventDefault();
    const address = parseCustomAddress(input.value);
    if (!address || ips.some(ip => ip.toLowerCase() === address)) {
      error.textContent = address ? 'This address is already listed.' : 'Enter an IPv4 address or domain.';
      input.setAttribute('aria-invalid', 'true');
      input.focus();
      return;
    }
    add(address);
  }}, el('label', {for:input.id}, 'Custom IPv4 address or domain'),
  el('div', {class:'custom-address-entry'}, input, el('button', {type:'submit'}, 'Add address')), error);
}
function removeCustomAddress(p, ip, discoveredIPs) {
  p.customAddresses = p.customAddresses.filter(address => address !== ip);
  if (!discoveredIPs.includes(ip)) {
    delete p.ips[ip];
    if (p.defaultAddress === ip) delete p.defaultAddress;
  }
  const prefix = 'custom|' + ip + '|';
  for (const rules of [p.endpoints, p.schemes, p.paths]) {
    for (const key of Object.keys(rules)) {
      if (key.startsWith(prefix)) delete rules[key];
    }
  }
  if (p.default?.startsWith(prefix)) delete p.default;
  change();
  adminUI();
}
function saveServiceOrder(containers, settings) {
  const ids = [...new Set(containers.map(c => c.identity))];
  const active = new Set(ids);
  let next = 0;
  settings.serviceOrder = (settings.serviceOrder || []).map(id => active.has(id) ? ids[next++] : id)
    .concat(ids.slice(next));
  change();
  adminUI();
}
function containerPanel(containers, settings) {
  let dragged;
  const selectedIndex = containers.findIndex(c => c.identity === selected);
  const name = c => settings.containers[c.identity]?.name?.trim() || c.name;
  const move = (from, to, focus) => {
    if (from < 0 || to < 0 || to >= containers.length || from === to) return;
    const [service] = containers.splice(from, 1);
    containers.splice(to, 0, service);
    selected = service.identity;
    saveServiceOrder(containers, settings);
    const activeRow = $('.container-list .selected');
    activeRow?.scrollIntoView({block:'nearest'});
    if (focus) {
      const control = $(focus);
      (control.disabled ? activeRow : control)?.focus();
    }
  };
  const list = el('div', {class:'container-list'}, containers.map((item, index) => el('button', {
    type:'button', class:item.identity === selected ? 'selected' : '',
    'aria-pressed':item.identity === selected, draggable:'true',
    onclick:() => { selected = item.identity; adminUI(); },
    ondragstart:event => {
      dragged = item;
      event.dataTransfer.setData('text/plain', name(item));
      event.dataTransfer.effectAllowed = 'move';
    },
    ondragover:event => {
      if (!dragged || dragged === item) return;
      event.preventDefault();
      event.dataTransfer.dropEffect = 'move';
      event.currentTarget.classList.add('drag-over');
    },
    ondragleave:event => event.currentTarget.classList.remove('drag-over'),
    ondragend:() => {
      dragged = undefined;
      list.querySelector('.drag-over')?.classList.remove('drag-over');
    },
    ondrop:event => {
      if (!dragged) return;
      event.preventDefault();
      event.currentTarget.classList.remove('drag-over');
      move(containers.indexOf(dragged), index);
    }
  }, (settings.containers[item.identity]?.hidden ? '◌ ' : '● ') + name(item) + ' · ' + item.state)));
  return el('aside', {class:'panel'}, el('h2', {}, 'Containers (' + containers.length + ')'),
    el('p', {class:'muted'}, 'Drag services or use the move buttons to change their dashboard order.'),
    el('div', {class:'row service-order-actions'},
      el('button', {id:'move-service-up', type:'button', disabled:selectedIndex <= 0,
        onclick:() => move(selectedIndex, selectedIndex - 1, '#move-service-up')}, 'Move up'),
      el('button', {id:'move-service-down', type:'button', disabled:selectedIndex < 0 || selectedIndex === containers.length - 1,
        onclick:() => move(selectedIndex, selectedIndex + 1, '#move-service-down')}, 'Move down'),
      el('button', {type:'button', disabled:containers.length < 2, onclick:() => {
        containers.sort((a, b) => name(a).localeCompare(name(b), undefined, {numeric:true, sensitivity:'base'}));
        saveServiceOrder(containers, settings);
      }}, 'Sort A–Z')),
    list);
}
function adminUI(){const {settings,snapshot}=model;settings.globalIps??={};settings.containers??={};const containers=snapshot.containers||[];if(!containers.some(c=>c.identity===selected))selected=containers[0]?.identity||'';const c=containers.find(c=>c.identity===selected);const save=el('button',{id:'save',class:'primary',disabled:!dirty||Boolean(saveRequest),onclick:saveSettings},'Save changes');const global=new Map();for(const a of snapshot.hosts||[])global.set(a.ip,(global.get(a.ip)||[]).concat('host: '+a.interface));for(const item of containers){for(const a of item.addresses||[])global.set(a.ip,(global.get(a.ip)||[]).concat(item.name+': '+a.interface));for (const address of settings.containers[item.identity]?.customAddresses || []) {
  global.set(address, (global.get(address) || []).concat(item.name + ': custom'));
}
for(const e of item.endpoints||[])if(e.kind!=='custom'&&!global.has(e.ip))global.set(e.ip,['published binding'])}for(const ip of Object.keys(settings.globalIps))if(!global.has(ip))global.set(ip,['not currently discovered']);const globalEntries = [...global].sort(([a], [b]) => a.localeCompare(b));
const globalPanel=el('section',{class:'panel'},el('h2',{},'Global network visibility'),el('p',{class:'muted'},'Uncheck an address to hide it from every service.'),
  visibilityActions('global addresses', settings.globalIps, globalEntries.map(([address]) => address)),
  globalEntries.map(([ip,labels])=>check(ip+' · '+[...new Set(labels)].join(', '),!settings.globalIps[ip],v=>{setVisibility(settings.globalIps,[ip],v);adminUI()})));const general=el('section',{class:'panel'},el('h2',{},'Dashboard settings'),field('Dashboard title',settings.title,v=>{settings.title=v;change()},{maxlength:'100'}),select('Theme',settings.theme,[['auto','System'],['light','Light'],['dark','Dark']],v=>{settings.theme=v;theme(v);change()}),check('Allow unauthenticated read-only dashboard access',!!settings.public,v=>{settings.public=v;change()}),el('small',{},'Public mode reveals all visible service endpoints to anyone able to reach this application.'));const left=containerPanel(containers,settings);let right=el('section',{class:'panel'},'No containers discovered yet.');if(c){const p=pref(c);
    const customAddresses = p.customAddresses || [];
    const endpoints = c.endpoints || [];
    const es = endpoints.filter(e => e.kind !== 'custom' || customAddresses.includes(e.ip));
    const discoveredIPs = [
      ...(c.addresses || []).map(address => address.ip),
      ...endpoints.filter(e => e.kind !== 'custom').map(e => e.ip)
    ];
    const ips = [...new Set([...discoveredIPs, ...customAddresses, ...Object.keys(p.ips)])].sort();
    const ports=[...new Set([...(c.ports||[]),...es.map(e=>e.port+'/'+e.protocol),...Object.keys(p.ports)])].sort((a,b)=>parseInt(a)-parseInt(b)||a.localeCompare(b));
    const editableIPs = ips.filter(ip => !settings.globalIps[ip]);
    const visibleIPs = editableIPs.filter(ip => !p.ips[ip]);
    const addressOptions = [['', 'Automatic'], ...visibleIPs.map(ip => [ip, ip])];
    if (p.defaultAddress && !visibleIPs.includes(p.defaultAddress)) {
      addressOptions.push([p.defaultAddress, p.defaultAddress + ' (hidden or unavailable)']);
    }
    const ipVisibility = el('div', {class:'section'},
      el('h3', {}, 'IP visibility'),
      visibilityActions('addresses', p.ips, editableIPs),
      select('Default address', p.defaultAddress || '', addressOptions, address => {
        if (address) {
          p.defaultAddress = address;
          if (p.default && p.default.split('|')[1] !== address) delete p.default;
        } else {
          delete p.defaultAddress;
        }
        change();
        adminUI();
      }),
      ips.map(ip => {
        const globallyHidden = Boolean(settings.globalIps[ip]);
        const custom = customAddresses.includes(ip);
        const label = ip + (custom ? ' (custom)' : '') + (globallyHidden ? ' (globally hidden)' : '');
        const toggle = check(label, !globallyHidden && !p.ips[ip],
          show => { setVisibility(p.ips, [ip], show); adminUI(); }, globallyHidden);
        return custom ? el('div', {class:'custom-address-row'}, toggle, el('button', {
          type:'button', 'aria-label':'Remove ' + ip,
          onclick:() => removeCustomAddress(p, ip, discoveredIPs)
        }, 'Remove')) : toggle;
      }),
      customAddressForm([...discoveredIPs, ...customAddresses], address => {
        p.customAddresses = [...customAddresses, address];
        change();
        adminUI();
      }));
    const portVisibility = el('div', {class:'section'},
      el('h3', {}, 'Port visibility'),
      el('small', {}, 'A port rule matches both published and target port numbers, with the specified transport protocol.'),
      visibilityActions('ports', p.ports, ports),
      ports.map(port => check(port, !p.ports[port], show => {
        setVisibility(p.ports, [port], show);
        adminUI();
      })));
    const candidate=es.filter(e=>!hidden(e,p));const options=[['','Automatic (prefer a visible web endpoint)'],...candidate.map(e=>[e.key,address(e)+'/'+e.protocol+' · '+e.kind])];if(p.default&&!candidate.some(e=>e.key===p.default))options.push([p.default,'Preferred endpoint currently hidden or unavailable']);const preferredEndpoint = select('Preferred endpoint', p.default || '', options, key => {
      const endpoint = candidate.find(e => e.key === key);
      if (p.defaultAddress && endpoint && endpoint.ip !== p.defaultAddress) delete p.defaultAddress;
      p.default = key;
      change();
      adminUI();
    });
    right=el('section',{class:'panel'},el('h2',{},c.name),el('p',{class:'muted'},c.image+' · '+c.state+' · '+c.mode),c.warning?el('p',{class:'warn'},c.warning):null,check('Show container on dashboard',!p.hidden,v=>{p.hidden=!v;change();adminUI()}),field('Display name (empty uses Docker name)',p.name,v=>{p.name=v;change()},{maxlength:'160'}),field('Category',p.category,v=>{p.category=v;change()},{maxlength:'100'}),field('Icon (emoji or short text)',p.icon,v=>{p.icon=v;change()},{maxlength:'16'}),ipVisibility,portVisibility,el('div',{class:'section'},el('h3',{},'Default endpoint'),preferredEndpoint),el('div',{class:'section'},el('h3',{},'Individual endpoints'),el('small',{},'HTTP/HTTPS defaults are guesses. Set non-web endpoints to address only.'),es.map(e=>{const blocked=!!(settings.globalIps[e.ip]||p.ips[e.ip]||p.ports[e.port+'/'+e.protocol]||p.ports[e.target+'/'+e.protocol]);return el('div',{class:'ep-settings'},check(address(e)+'/'+e.protocol+' · '+e.kind+(e.target!==e.port?' → '+e.target:'')+(blocked?' (filtered above)':''),!blocked&&!p.endpoints[e.key],v=>{setVisibility(p.endpoints,[e.key],v);adminUI()},blocked),e.protocol==='tcp'?el('div',{class:'row'},select('Link protocol',p.schemes[e.key]||'',[['','Auto ('+e.scheme+')'],['http','HTTP'],['https','HTTPS'],['none','Address only']],v=>{if(v)p.schemes[e.key]=v;else delete p.schemes[e.key];change()}),field('URL path',p.paths[e.key],v=>{if(v)p.paths[e.key]=v;else delete p.paths[e.key];change()},{placeholder:'/',maxlength:'1024'})):null)})));}app.replaceChildren(el('div',{class:'row sticky'},el('h1',{},'Administration'),el('div',{class:'spacer'}),button('Refresh discovery',async()=>{if(dirty&&!confirm('Discard unsaved changes and reload?'))return;dirty=false;model=null;await route()}),save),el('div',{id:'notice',class:'notice'},dirty?'Unsaved changes':''),...(snapshot.warnings||[]).map(w=>el('p',{class:'warn'},w)),el('div',{class:'split'},left,right),globalPanel,general);theme(settings.theme)}
async function route() {
  const epoch = ++viewEpoch;
  setNav();
  const page = location.hash.slice(1) || 'dashboard';
  try {
    if (!status.configured) {
      authForm(true);
      return;
    }
    if (!status.authenticated && (!status.public || page === 'login' || page === 'admin')) {
      authForm(false);
      return;
    }
    if (page === 'admin' && status.authenticated) {
      if (!model) {
        if (saveRequest) await saveRequest.catch(() => {});
        if (epoch !== viewEpoch) return;
        const loaded = await api('admin');
        if (epoch !== viewEpoch) return;
        model = loaded;
      }
      adminUI();
      return;
    }
    await renderDashboard(epoch);
  } catch (error) {
    if (epoch === viewEpoch) {
      app.replaceChildren(el('div', {class:'panel warn'}, error.message, button('Reload', () => boot())));
    }
  }
}
async function boot(){try{status=await api('status');csrf=status.csrf||'';await route()}catch(e){app.replaceChildren(el('p',{class:'warn'},e.message))}}
window.addEventListener('hashchange', () => {
  if (location.hash !== '#admin') {
    if (dirty && !confirm('Discard unsaved changes?')) {
      location.hash = 'admin';
      return;
    }
    dirty = false;
    model = null;
  }
  route();
});
window.addEventListener('beforeunload',e=>{if(dirty){e.preventDefault();e.returnValue=''}});setInterval(()=>{if(location.hash!=='#admin'&&location.hash!=='#login'&&status.configured&&(status.authenticated||status.public)&&!app.contains(document.activeElement))route()},15000);boot();
