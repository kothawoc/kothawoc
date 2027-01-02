"""Fills in the forms of Thunderbird for the pictures in the guides: pictures.py SCREEN LANGUAGE

pictures.sh runs it in a container. It talks to Thunderbird with its Marionette protocol."""
import json, os, socket, subprocess, sys, time


class M:
    def __init__(s,port):
        for _ in range(200):
            try: s.k=socket.create_connection(('127.0.0.1',port)); break
            except OSError: time.sleep(.2)
        s.k.settimeout(40); s.n=0; s.read(); s.cmd('WebDriver:NewSession',{}); s.cmd('Marionette:SetContext',{'value':'chrome'})
    def read(s):
        b=b''
        while not b.endswith(b':'): b+=s.k.recv(1)
        n=int(b[:-1]); d=b''
        while len(d)<n: d+=s.k.recv(n-len(d))
        return json.loads(d)
    def cmd(s,name,p):
        s.n+=1; m=json.dumps([0,s.n,name,p]).encode(); s.k.sendall(str(len(m)).encode()+b':'+m); r=s.read()
        if r[2]: raise RuntimeError(r[2].get('message'))
        return r[3]
    def js(s,code,*a):
        return s.cmd('WebDriver:ExecuteAsyncScript',{'script':'const done=arguments[arguments.length-1];(async()=>{'+code+'})().then(done,e=>done("ERR "+e+" "+e.stack))','args':list(a),'sandbox':'system','newSandbox':False})['value']


PRE='''const w=Services.wm.getMostRecentWindow("mail:3pane");const sleep=t=>new Promise(r=>w.setTimeout(r,t));
const deep=(root,sel)=>{for(const e of root.querySelectorAll("*")){if(e.matches(sel)&&e.getClientRects().length)return e;if(e.shadowRoot){const r=deep(e.shadowRoot,sel);if(r)return r}}return null};
const wait=async(sel,root=w.document)=>{for(let i=0;i<150;i++){const e=deep(root,sel);if(e)return e;await sleep(100)}throw new Error("no "+sel)};
const put=(e,v)=>{e.focus();if(e.localName=="menulist"){e.value=v;e.dispatchEvent(new e.ownerDocument.defaultView.CustomEvent("command",{bubbles:true}))}else{e.value=v};for(const t of["input","change"])e.dispatchEvent(new e.ownerDocument.defaultView.Event(t,{bubbles:true,composed:true}));e.blur&&0};
const list=root=>{let o=[];const f=r=>{for(const e of r.querySelectorAll("*")){if(/^(input|select|button|menulist|textbox|a)$/.test(e.localName)&&e.getClientRects().length)o.push(e.localName+"#"+e.id+"."+e.className+"="+(e.value??"")+"|"+(e.textContent||"").trim().slice(0,30));if(e.shadowRoot)f(e.shadowRoot)}};f(root);return o.join("\\n")};
const rect=e=>{const g=e.ownerDocument.defaultView,r=e.getBoundingClientRect();return [Math.round(r.x+g.mozInnerScreenX),Math.round(r.y+g.mozInnerScreenY),Math.round(r.width),Math.round(r.height)]};
'''
def J(m,c,*a): return m.js(PRE+c,*a)
def snap(n,path,r=None):
    subprocess.run(['import','-display',f':{n}','-window','root',*(['-crop','%dx%d+%d+%d'%(r[2],r[3],r[0],r[1]),'+repage'] if r else []),path],check=True)

N, O = int(sys.argv[1]), f'/tmp/out/{sys.argv[2]}'; os.makedirs(O, exist_ok=True)
m=M(2800+N)
def step(c):
    r=J(m,c)
    if isinstance(r,str) and r.startswith('ERR'): print(O,r[:400])
    return r
WIN='''const winOf=p=>[...Services.wm.getEnumerator(null)].find(x=>p.test(x.location.href));const outer=d=>[d.mozInnerScreenX-1,d.mozInnerScreenY-20,d.innerWidth+2,d.innerHeight+21].map(Math.round);
const hub=()=>{const h=w.document.querySelector("account-hub-container");return h.shadowRoot??h};'''
def go(name,c): 
    r=step(WIN+c); time.sleep(.4)
    if isinstance(r,list): snap(N,f'{O}/thunderbird-{name}.png',r)
go('mail','''put(await wait("#realName"),"Anna Winter");put(await wait("#email"),"anna@winter.example");await sleep(300);(await wait("account-hub-footer #forward")).click();
put(await wait("#incomingHostname"),"127.0.0.1");put(await wait("#incomingPort"),"5143");put(await wait("#incomingUsername"),"me@kothawoc");
put(await wait("#incomingAuthMethodSelect"),"3");put(await wait("#incomingConnectionSecuritySelect"),"0");await sleep(600);return rect(deep(hub(),"dialog"))''')
go('groups','''deep(hub(),"dialog").close();const {MailServices}=ChromeUtils.importESModule("resource:///modules/MailServices.sys.mjs");
const s=MailServices.accounts.createIncomingServer("me","127.0.0.1","nntp");s.port=1119;s.prettyName="Kothawoc";const a=MailServices.accounts.createAccount();a.incomingServer=s;const id=MailServices.accounts.createIdentity();id.email="me@kothawoc.example";id.fullName="Anna Winter";a.addIdentity(id);s.QueryInterface(Ci.nsINntpIncomingServer).pushAuth=true;
w.MsgAccountManager("am-server.xhtml",s);await sleep(3000);const d=w.document.getElementById("tabmail").currentTabInfo.browser.contentDocument.getElementById("contentFrame");
const f=rect(d),e=d.contentDocument.getElementById("nntp.pushAuth"),q=e.getBoundingClientRect();return [f[0]+8,f[1]+20,f[2]-16,Math.round(q.bottom)+2]''')
go('chat','''w.openDialog("chrome://messenger/content/chat/imAccountWizard.xhtml","","chrome,centerscreen");await sleep(1500);const d=winOf(/imAccountWizard/);const l=d.document.getElementById("protolist");
l.selectedItem=[...l.children].find(i=>/matrix/i.test(i.value||i.getAttribute("value")||i.textContent));await sleep(300);d.document.querySelector("wizard").advance();await sleep(700);put(d.document.getElementById("name"),"me");put(d.document.getElementById("username-split-0"),"http://127.0.0.1:8008");await sleep(300);d.focus();return outer(d)''')
go('calendars','''winOf(/imAccountWizard/).close();w.openDialog("chrome://calendar/content/calendar-creation.xhtml","","chrome,titlebar,resizable,centerscreen",{});await sleep(1500);const d=winOf(/calendar-creation/);d.document.getElementById("calendar-type").value="network";await sleep(300);
d.document.querySelector("dialog").getButton("accept").click();await sleep(800);put(d.document.getElementById("network-username-input"),"me");put(d.document.getElementById("network-location-input"),"http://127.0.0.1:5233");await sleep(400);return outer(d)''')
go('ldap','''winOf(/calendar-creation/).close();w.openAccountHubABDialog();await sleep(2500);const b=await wait("address-book-option-select button:not([disabled])",hub());b.value="ldapAccountSubview";b.click();await sleep(1500);
for(const [k,v] of Object.entries({name:"Kothawoc",hostname:"127.0.0.1",port:"5389",baseDN:"dc=kothawoc",bindDN:"cn=me,dc=kothawoc"})){let e=deep(hub(),"address-book-ldap-account-form #"+k);if(!e){deep(hub(),"#advancedConfigurationLdap").click();await sleep(400);e=await wait("address-book-ldap-account-form #"+k,hub())}put(e,v)}await sleep(600);return rect(deep(hub(),"dialog"))''')
