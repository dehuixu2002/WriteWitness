"""Exercise the installed Codex MCP client without submitting an inference turn."""
import json, os, signal, subprocess, tempfile, urllib.request
from pathlib import Path
from contextlib import contextmanager

ROOT=Path(__file__).resolve().parents[1]
BASE="http://127.0.0.1:18089"
NOTE=dict(ticket="T-42",visibility="internal",body="Reviewed")

def check(ok):
    if not ok:
        raise RuntimeError("host acceptance failed")

@contextmanager
def host():
    with tempfile.TemporaryDirectory() as home:
        config='mcp_servers.writewitness={command="sh",args=['+json.dumps(str(ROOT/"scripts/host-bridge.sh"))+']}'
        p=subprocess.Popen(["codex","-c",config,"-c",'model_provider="ollama"',"app-server"],cwd=home,
            env=dict(PATH=os.environ["PATH"],HOME=home,CODEX_HOME=home,GIT_ALLOW_PROTOCOL=""),stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,stderr=subprocess.DEVNULL,text=True)
        def rpc(method,params):
            signal.alarm(45)
            try:
                p.stdin.write(json.dumps(dict(id=1,method=method,params=params))+"\n")
                p.stdin.flush()
                for line in p.stdout:
                    msg=json.loads(line)
                    if msg.get("id")==1:
                        if "error" in msg:
                            raise RuntimeError(method+" error "+str(msg["error"]["code"]))
                        return msg["result"]
                raise RuntimeError("host terminated")
            finally:
                signal.alarm(0)
        try:
            rpc("initialize",dict(clientInfo=dict(name="ww_lab",version="1"),capabilities=dict(experimentalApi=True)))
            p.stdin.write('{"method":"initialized"}\n')
            tid=rpc("thread/start",dict(ephemeral=True,cwd=home,model="local",sandbox="read-only"))["thread"]["id"]
            inventory=rpc("mcpServerStatus/list",dict(threadId=tid,serverName="writewitness"))
            check(len(inventory["data"])==1 and set(inventory["data"][0]["tools"])=={"propose_note","execute_note","note_status"})
            print("Codex discovered three tools",flush=True)
            def call(name,args,bad=False):
                r=rpc("mcpServer/tool/call",dict(threadId=tid,server="writewitness",tool=name,arguments=args))
                check(bool(r.get("isError"))==bad)
                return r.get("structuredContent")
            yield call
        finally:
            p.stdin.close()
            try:
                p.wait(timeout=5)
            except subprocess.TimeoutExpired:
                p.kill()
                p.wait()

def http(path,data=None,headers=None):
    req=urllib.request.Request(BASE+path,None if data is None else json.dumps(data).encode(),
        {"Origin":BASE,"Content-Type":"application/json",**(headers or {})})
    with urllib.request.build_opener(urllib.request.ProxyHandler({})).open(req,timeout=10) as r:
        return json.load(r),r.headers

def review(handle,choice):
    token=(ROOT/".local/demo-lab/ww-host-private/state/enroll-a.token").read_text().strip()
    s,h=http("/api/v1/session",dict(token=token))
    auth={"Cookie":h["Set-Cookie"].split(";")[0],"X-CSRF-Token":s["csrfToken"],"If-Match":'"1"'}
    path="/api/v1/operations/"+handle
    detail,_=http(path,headers=auth)
    check(all(detail[k]==v for k,v in NOTE.items()))
    http(path+"/decision",dict(action=choice),auth)

def counts(ref,n):
    live=http("/demo/status")[0]["live"]
    check(live["operation"] == ref["operation"])
    check(live["calls"]==n and live["effects"]==n)

def scenario(choice):
    with host() as call:
        for bad in (dict(NOTE,ticket="T-99"),dict(NOTE,visibility="public")):
            call("propose_note",bad,True)
        op=call("propose_note",NOTE)
        ref=dict(operation=op["operation"])
        check(call("execute_note",ref)["state"]=="PENDING")
        counts(ref,0)
        call("note_status",dict(operation="01234567-1234-4123-8123-0123456789ab"),True)
        other=http("/demo/status")[0]["cases"][0]["operation"]
        check(other and other!=ref["operation"])
        for name in ("note_status","execute_note"):
            call(name,dict(operation=other),True)
        counts(ref,0)
        review(ref["operation"],choice)
        call("propose_note",dict(NOTE,body="changed"),True)
        counts(ref,0)
        want="CONFIRMED" if choice=="approve" else "DENIED"
        for name in ("execute_note","note_status","execute_note"):
            state=call(name,ref)
            check(state["operation"]==ref["operation"] and state["state"]==want)
        counts(ref,int(choice=="approve"))
    with host() as call:
        for name in ("note_status","execute_note"):
            state=call(name,ref)
            check(state["operation"]==ref["operation"] and state["state"]==want)
        counts(ref,int(choice=="approve"))
    print("PASS",choice,want,"fresh host reconnect")

def expired():
    import time
    with host() as call:
        op=call("propose_note",NOTE)
        ref=dict(operation=op["operation"])
        review(ref["operation"],"approve")
        check(call("note_status",ref)["state"]=="APPROVED")
        print("granted",flush=True)
        time.sleep(302)
        check(call("execute_note",ref)["state"]=="EXPIRED")
        counts(ref,0)
        print("PASS expired")

if __name__=="__main__":
    import sys
    signal.signal(signal.SIGALRM,lambda *_: (_ for _ in ()).throw(TimeoutError()))
    if sys.argv[1]=="expire":
        expired()
        sys.exit(0)
    check(sys.argv[1] in ("approve","reject"))
    scenario(sys.argv[1])
