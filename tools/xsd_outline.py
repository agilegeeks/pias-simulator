import sys
from lxml import etree as ET
XS='{http://www.w3.org/2001/XMLSchema}'
path,start,maxd=sys.argv[1],sys.argv[2],int(sys.argv[3])
root=ET.parse(path).getroot()
types={e.get('name'):e for e in root if e.tag in (XS+'complexType',)}
def attrs_of(ct):
    out=[]
    for a in ct.iter(XS+'attribute'):
        out.append(('@'+(a.get('name') or a.get('ref')), a.get('use','opt'), a.get('type','')))
    return out
def walk(e, ind, depth, seen=()):
    for c in e:
        t=c.tag
        if t==XS+'element':
            nm=c.get('name') or c.get('ref')
            print(' '*ind+f"<{nm}> min={c.get('minOccurs','1')} max={c.get('maxOccurs','1')} type={c.get('type','')}")
            if depth>0:
                if c.get('type') in types and c.get('type') not in seen:
                    walk_ct(types[c.get('type')],ind+2,depth-1,seen+(c.get('type'),))
                else: walk(c,ind+2,depth-1,seen)
        elif t==XS+'attribute':
            print(' '*ind+f"@{c.get('name') or c.get('ref')} use={c.get('use','opt')} type={c.get('type','')}"+(" [enum]" if c.find('.//'+XS+'enumeration') is not None else ""))
        elif t in (XS+'extension',):
            b=c.get('base')
            print(' '*ind+f"extends {b}")
            if b in types and b not in seen: walk_ct(types[b],ind+2,depth,seen+(b,))
            walk(c,ind,depth,seen)
        elif t in (XS+'annotation',): continue
        else:
            walk(c,ind,depth,seen) if t in (XS+'complexType',XS+'sequence',XS+'choice',XS+'complexContent',XS+'all',XS+'simpleContent') else None
def walk_ct(ct,ind,depth,seen): walk(ct,ind,depth,seen)
for e in root:
    if e.tag==XS+'element' and e.get('name')==start:
        print(f"<{start}>"); walk(e,2,maxd)
