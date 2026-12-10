# Read an EF_SMS record; print the service-centre timestamp only for the trusted command.
function oct(i) {
    return 16*(index(hex,substr(record,2*i+1,1))-1) + index(hex,substr(record,2*i+2,1))-1
}
function digits(i, b,lo,hi) {
    b=oct(i); lo=b%16; hi=int(b/16)
    if (lo>9 || hi>9) exit
    return lo*10+hi
}
BEGIN {hex="0123456789ABCDEF"}
{
    record=toupper($0)
    if (length(record)!=352 || record ~ /[^0-9A-F]/) exit
    status=oct(0)%8
    if (status!=1 && status!=3) exit
    p=2+oct(1)
    if (p>14 || oct(p)%4!=0 || int(oct(p)/64)%2!=0) exit
    count=length(sender)
    if (oct(p+1)!=count || (oct(p+2)!=145 && oct(p+2)!=129)) exit
    for (i=0;i<count;i++) {
        pair=oct(p+3+int(i/2))
        digit=(i%2 ? int(pair/16) : pair%16)
        if (digit != substr(sender,i+1,1)+0) exit
    }
    if (count%2 && int(pair/16)!=15) exit
    p+=3+int((count+1)/2)
    dcs=oct(p+1); p+=2
    if (dcs<32) alphabet=int(dcs/4)%4
    else if (dcs>=240 && dcs<248) alphabet=int(dcs/4)%2
    else exit
    n=oct(p+7); size=length(trigger); start=p+8
    if (alphabet>2 || n!=(alphabet==2 ? size*2 : size)) exit
    for (i=0;i<size;i++) {
        ch=substr(trigger,i+1,1)
        if (ch=="/") want=47
        else if (ch=="_") want=(alphabet==0 ? 17 : 95)
        else if (ch ~ /[0-9]/) want=48+ch
        else want=96+index("abcdefghijklmnopqrstuvwxyz",ch)
        if (alphabet==0) {
            bit=i*7; ptr=start+int(bit/8)
            got=int((oct(ptr)+256*oct(ptr+1))/(2^(bit%8)))%128
        } else if (alphabet==1) got=oct(start+i)
        else got=256*oct(start+2*i)+oct(start+2*i+1)
        if (got!=want) exit
    }
    z=oct(p+6); tens=z%8; ones=int(z/16)
    if (ones>9 || tens*10+ones>56) exit
    delta=(tens*10+ones)*900
    if (z%16>=8) delta=-delta
    printf "20%02d-%02d-%02d %02d:%02d:%02d %d\n",digits(p),digits(p+1),digits(p+2),digits(p+3),digits(p+4),digits(p+5),delta
}
