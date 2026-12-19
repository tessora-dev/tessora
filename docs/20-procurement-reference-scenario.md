# Procurement reference scenario
Use examples/procurement.yaml with examples/award.json and the recorded fixtures. This is a full business case expressed as orchestration plus locked domain services. A table row, an agent and a human decision have different authority.

![case diagram](../design/case.svg)

## Expected evidence
Bob requests three servers for TWD 3,000,000. The first review reports missing warranty evidence. Bob files revision two. John approves that revision. May claims the review. A, B and C bid 2,850,000, 2,720,000 and 2,950,000 respectively. B falls short on required specifications. The AI and May inspect the same sealed set. May recommends A with a documented reason. Alex approves the award digest. ERP returns PO-00389.

Bob and IT accept delivery. Finance compares PO, receipt and invoice. Carol signs the payable revision. The ERP adapter sends a single operation key. The case closes only after an authoritative payment receipt. The test oracle requires one PO and one payment effect even after redelivery.

## Distinct return paths
A document correction invalidates dependent checks. An award revision repeats award routing. A receipt failure requests remediation. An invoice discrepancy returns to finance review. Rejection ends the nominated stage. Withdrawal after an external effect opens compensation. Keep every earlier decision and the versions it covered.
