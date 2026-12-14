import sys,struct,json,time,subprocess
# 使い方: l2check.py <pid> <&mheap_.arenas[0]> <番地>...
pid=int(sys.argv[1]); arenas=int(sys.argv[2],16)
mem=open(f'/proc/{pid}/mem','rb',0); pm=open(f'/proc/{pid}/pagemap','rb',0)
def rd(a,n=8):
    mem.seek(a); return mem.read(n)
def present(a):
    pm.seek((a>>12)*8); v=struct.unpack('<Q',pm.read(8))[0]; return bool(v>>63&1)
l2=struct.unpack('<Q',rd(arenas))[0]
for s in sys.argv[3:]:
    v=int(s,16); idx=((v-0xffff800000000000)&(2**64-1))>>26; ent=l2+idx*8
    print(json.dumps({"addr":s,"idx":idx,"l2_entry":hex(ent),"page_present_before":present(ent)}))
