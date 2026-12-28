"""Loopback Standard Webhooks receiver. Never contacts a network service."""
import http.server,base64,hashlib,hmac,json,sys,time,pathlib

def seed():return json.loads((pathlib.Path(__file__).parent/'seeds/events.json').read_text())
state=seed()
class Receiver(http.server.BaseHTTPRequestHandler):
    def log_message(self,*args):pass
    def send(self,status,body={},**headers):
        b=json.dumps(body).encode();self.send_response(status)
        self.send_header('Content-Length',str(len(b)))
        self.send_header('Content-Type','application/json')
        for k,v in headers.items():self.send_header(k,v)
        self.end_headers();self.wfile.write(b)
    def do_GET(self):
        if self.path=='/_twin/state':self.send(200,state)
        else:self.send(404)
    def do_POST(self):
        global state
        raw=self.rfile.read(int(self.headers.get('Content-Length','0')))
        if self.path=='/_twin/reset':state=seed();return self.send(200)
        if self.path=='/_twin/fault':state['fault']=json.loads(raw)['fault'];return self.send(200)
        if self.headers.get('Authorization') or self.headers.get('Cookie'):return self.send(403)
        ident=self.headers.get('webhook-id','')
        ts=self.headers.get('webhook-timestamp','0')
        signatures=self.headers.get('webhook-signature','').split()
        matched=[]
        for index,key in enumerate(state['keys']):
            signed=(ident+'.'+ts+'.').encode()+raw
            sig='v1,'+base64.b64encode(hmac.new(base64.b64decode(key[6:]),signed,hashlib.sha256).digest()).decode()
            if any(hmac.compare_digest(z,sig) for z in signatures):matched.append(index)
        sub=self.headers.get('X-MCP-Subscription-Id')
        if not ident or not sub or abs(int(ts)-time.time())>60 or not matched:return self.send(401)
        item=json.loads(raw)
        entry={'id':ident,'path':self.path,'sub':sub,'keys':matched,'time':ts}
        fault=state['fault']
        if item.get('type')=='verification':
            state['challenges'].append(entry)
            if fault=='redirect':return self.send(307,Location='/other')
            return self.send(200,{'challenge':'wrong' if fault=='bad' else item['challenge']})
        if ident!=item['eventId']:return self.send(400)
        state['deliveries'].append({**entry,'body':item})
        if fault=='once':state['fault']='none';return self.send(503)
        if fault=='gone':return self.send(410)
        if fault=='large':return self.send(413)
        self.send(200)

if __name__=='__main__':
    http.server.HTTPServer(('127.0.0.1',int(sys.argv[1]) if len(sys.argv)>1 else 9313),Receiver).serve_forever()
