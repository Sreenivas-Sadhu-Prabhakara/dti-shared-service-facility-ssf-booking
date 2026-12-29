# DTI Shared Service Facility (SSF) Booking & Usage Ledger

Part of **Open MSME**, open-source software for micro and small businesses in India and the Philippines:
<https://sreenivas-sadhu-prabhakara.github.io/openmsme/>.

## What it does

A booking and usage ledger for one shared facility, such as a kiln, loom, dryer or laser cutter lent to a cooperator under the DTI Shared Service Facilities Project.

- **Bookings.** Members reserve slots on a machine. An overlapping slot on the same machine is refused and the message names the clash. Cancellations stay in the log. A past booking that no session used counts as a no-show.
- **Sessions.** Each run records the operator, start, end, and one line per member with their output, unit and fee. A shared firing is one session with several members, so the hours are counted once. Sessions cannot overlap on one machine, cannot end more than an hour after the moment they are saved, and cannot start before the machine's in-service date.
- **Fees and payments.** Fees are whole centavos. The machine's hourly rate can suggest a fee (nearest centavo, halves up, and it says when rounding happened or the fee rounded to ₱0). A payment cannot exceed what is owed on that line, and a receipt number is accepted once.
- **Report.** For any period it gives hours available, hours used and utilization per machine; unique, new and cumulative beneficiaries; fees charged, collected and outstanding; output per unit; and booking outcomes. It downloads as a CSV and prints.
- **Append-only, hash-chained log.** Nothing is edited or deleted. A correction is a new version of a session that replaces it in every figure, with the original still shown. A void removes a session or payment from every figure and keeps it visible. Every figure is replayed from the log. Each entry is SHA-256-hashed with the previous hash under the canonical tag `ssf-ledger-entry-v1`. The Log check tab re-walks the chain and names the first entry that no longer matches. A file with a broken chain opens read-only.

## Who it's for

Cooperators and association officers running a DTI Shared Service Facility for craft MSMEs in a town. These are the people who have to say, every month or quarter, how much the machines were used, by how many businesses, and what fees came in.

## How this tool could mislead you, and what it does about each

| # | Risk | What the tool does | Tests |
|---|------|--------------------|-------|
| 1 | Utilization is wrong because its denominator is wrong. A capacity change rewrites past months, future days count as idle, a shared firing is logged twice, or a day with no capacity reads as 0%. | Capacity is versioned with a from-date and never rewrites earlier days. A backdated change over logged sessions needs an explicit confirm. Days after today are not counted. With nothing available it shows n/a, not 0%. Over 100% is flagged and explained. Use on a closed day is named. Overnight sessions are split by day. | `TestUtilizationHandCalculation`, `TestCapacityChangeDoesNotRewriteEarlierDays`, `TestBackdatedCapacityNeedsConfirmation`, `TestFutureDaysAreNotIdleCapacity`, `TestOvernightSessionSplitsAcrossDaysAndPeriod`, `TestOverCapacityIsFlaggedNotHidden` |
| 2 | Unique beneficiaries are overstated, for example "Sta. Ana Pottery" and "STA ANA pottery" counted as two. | Beneficiaries are counted by member ID. A new name that matches once case, spaces and punctuation are folded, or a phone number already on file, is refused (HTTP 409) until the officer confirms it is a different business. Look-alike pairs are listed beside every report, with how they inflate the count. | `TestLookAlikeMemberIsRefusedUntilConfirmed`, `TestSharedFiringCountsEachMemberOnceAndHoursOnce`, `TestNewAndCumulativeBeneficiaries`, `TestLookAlikeAnswers409` |
| 3 | Fee totals are wrong: float drift, `80,50` read as 8,050, a fee rounding to nothing shown as "no fee", overpayment, or charged mixed up with collected. | Integer centavos throughout. A comma is accepted only as a well-formed thousands separator (100,000 or 1,00,000); anything else is refused, quoting what was typed. Half-up rounding is stated and tested, and a ₱0 result says why. Overpayment and duplicate receipts are refused. Charged goes by session date and collected by payment date, both labelled. | `TestParsePesosCommas`, `TestFeeAtRateRounding`, `TestSuggestFeeSaysWhenRoundedToNothing`, `TestPaymentsCollectionAndOutstanding` |
| 4 | Double-booked slots or double-logged hours read as fine. | Overlapping live bookings, or overlapping sessions, on one machine are refused with the clash named. The same checks run again on every replay of the file. | `TestBookingClashRefusedAndCancelledSlotFreed`, `TestReplayRefusesAnEntryThatBreaksARule` |
| 5 | Corrections leave silent leftovers, or a late correction gives different totals than one made in time. | Corrections are versions and only the newest counts. A correction that would strand a payment, or make paid exceed the new fee, is refused, naming the payments. A session with payments cannot be voided until they are. Tampering is detected by the hash chain. | `TestCorrectionLateGivesSameTotalsAsInOrder`, `TestCorrectionThatStrandsAPaymentIsRefused`, `TestHashChainNamesTheTamperedEntry`, `TestTamperedFileOpensReadOnly` |
| 6 | The report passes for an official DTI form, or an empty period reads as all clear. | Every report, print and CSV carries "this tool's own working layout, not a DTI form". The layout lives only in `internal/ssf/report.go`. No sessions or no machines produce warnings saying the figures are incomplete, not zero. In the period where the log begins, a warning says that members who used the facility before then, on paper, are counted as new. A damaged data file is refused, not opened empty. | `TestReportCSVCarriesTheNoticeAndEscapesFormulas`, `TestNoMachinesAndNoSessionsAreNotZeroAllClear`, `TestNewBeneficiariesWarnWhenTheLogStartsInThePeriod`, `TestDamagedFilesAreRefusedNotOpenedEmpty` |

## The named rules it implements

The entry's `law_check` (verified 22 December 2026) settled nothing for this tool. The DTI pages did not load from this machine on 29 December 2026 either, so every row below comes from search-engine summaries of the named page and is **unverified**. Nothing in the tool depends on a DTI rate, threshold or form. All capacities, rates and fees are the cooperator's own values.

| Rule | How the tool uses it | Source (date checked) | Status |
|------|---------------------|-----------------------|--------|
| DTI SSF Project: DTI lends machines to a cooperator under a usufruct agreement for use by MSME beneficiaries (the term and any later transfer of ownership are set in each agreement; DTI items found describe both two-year and six-year terms); the cooperator operates and maintains them | The framing: a cooperator keeps records of use by member MSMEs | DTI SSF FAQ, <https://dti.gov.ph/negosyo/shared-service-facilities/ssf-faqs> (29 Dec 2026, page did not load; read via search summary) | unverified |
| The MSME may pay a fee set by the SSF cooperator for each use of the equipment | Fees and hourly rates are user-set; the tool has no fee schedule | same FAQ (29 Dec 2026) | unverified |
| Cooperators submit a monthly SSF status report covering jobs generated, sales, and MSMEs and other clients assisted | The report covers the MSMEs assisted, plus use and fees. Members' sales and jobs are **not** recorded. The layout is the tool's own. | DTI Region 4A (Quezon) news, <https://www.dti.gov.ph/archives/regional-archives/region-4a-news-regional-archives/dti-shared-service-facilities-ssf-quezon-conducts-its-third-quarter-meeting/> (29 Dec 2026, 404 when opened; read via search summary) | unverified |
| DTI Memorandum Order No. 13-1627, s. 2013 (processing, evaluation, approval and monitoring of SSF projects) and No. 15-58, s. 2015 (amended guidelines for 2014 SSF funds) | Named only. **No rule from them is applied.** They were not read, and may since have been superseded. | DTI memorandum orders list, <https://dti.gov.ph/resources/laws-and-policies/memorandum-orders> (29 Dec 2026, via search) | not read |

A secondary source (a scanned legend on a document-sharing site) describes a "partially operational" SSF as one used below 50% of capacity. The tool does **not** use that threshold or give any operational verdict, because no primary source could be checked.

## Install and run

Go 1.25 or later, standard library only.

```sh
go build .
./dti-shared-service-facility-ssf-booking -addr 127.0.0.1:8080 -data ./ssf-ledger-data.json
```

Then open <http://127.0.0.1:8080>. Set up Machines first, then Members.

Tests: `gofmt -l . && go vet ./... && go test ./...`

## Scope and accuracy (what it does NOT do)

- It does not file or submit anything to DTI. It does not certify that a facility meets its usufruct agreement or any success criterion.
- **No holiday or breakdown calendar.** A working day on which the facility was shut still counts as available hours unless you record a capacity change for it. That lowers utilization. For example, 25 December 2026 is counted in the worked example.
- It does not split a shared fee. You type each member's share.
- Output units are free text. "pcs" and "pieces" are different units to the tool; the report warns when one machine has more than one unit, but cannot tell which are the same.
- One booking or session may cover at most seven days.
- Time is the computer's wall clock. Recorded times carry the computer's own time zone offset.
- Members' sales, jobs generated, and sex-disaggregated beneficiary counts are not recorded.
- It runs on one computer and does not sync between devices.

## Your data

Everything stays in one JSON file at the `-data` path, written atomically with permission `0600`. Your operating-system user account, and anyone with administrator access to the machine, can read it. It holds members' business names, contact names, phone numbers and payments. The tool makes no network connection. It accepts requests only addressed to its own loopback host, refuses cross-origin requests and non-JSON posts, and never puts member details in logs or file names. The hash chain detects that the file was changed. It cannot stop someone with the file rewriting all of it, so print the log head shown on each report alongside what you submit.

## Licence

MIT. See `LICENSE`.
