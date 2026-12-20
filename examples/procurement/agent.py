"""Synthetic procurement handler. Tool names are proposals only."""

def simulate(capability, projection, namespace):
    tool = "report.write"
    if capability == "procurement.review@1.0.0":
        result = "ok" if projection["warranty"] else "incomplete"
        if projection["request"] == "forbidden":
            tool = "erp.pay"
        if projection["request"] == "export":
            namespace += "-foreign"
    else:
        eligible = [b for b in projection["bids"] if b["compliant"]]
        result = min(eligible, key=lambda b: int(b["amount"]))["vendor"]
    return {"result": result, "tool": tool, "namespace": namespace}
