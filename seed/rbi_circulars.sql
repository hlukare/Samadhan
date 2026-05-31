-- Seed RBI master circulars used by the RAG pipeline (Master Plan §5,
-- Ops Spec §9 reply assembly + §11 audit trail).
--
-- The bodies are HACKATHON DEMO EXCERPTS — paragraph-anchored summaries
-- of the public RBI master circulars / directions referenced below. They
-- are NOT verbatim regulatory text; they exist so the chunker, retriever,
-- and drafter have realistic citable passages for the demo flow.
--
-- For production: replace each body with the verbatim text of the
-- circular fetched from rbi.org.in. The chunker auto-rechunks any
-- circular whose body changes.
--
-- Idempotent: ON CONFLICT (circular_no) DO NOTHING. Re-runs are safe.

INSERT INTO rbi_circulars (circular_no, title, source_url, issued_on, body) VALUES
(
    'RBI/2017-18/15-DPSS',
    'Customer Protection — Limiting Liability of Customers in Unauthorised Electronic Banking Transactions',
    'https://www.rbi.org.in/Scripts/NotificationUser.aspx?Id=11040',
    '2017-07-06',
$$Para 1. Scope. This master circular applies to all unauthorised electronic banking transactions, including UPI, IMPS, NEFT, RTGS, mobile and internet banking debits, and card-not-present transactions, on the accounts of bank customers maintained with scheduled commercial banks.

Para 2. Customer obligation to report. The customer shall notify the bank of an unauthorised electronic transaction at the earliest. The customer's liability is determined with reference to the number of working days, counted from the receipt of the communication from the bank, within which the customer notifies the bank.

Para 3. Zero customer liability. A customer's entitlement to zero liability shall arise where the unauthorised transaction occurs in the following events: (a) contributory fraud, negligence, or deficiency on the part of the bank, irrespective of whether or not the transaction is reported by the customer; (b) third-party breach where the deficiency lies neither with the bank nor with the customer but lies elsewhere in the system, and the customer notifies the bank within three working days of receiving the communication from the bank regarding the unauthorised transaction.

Para 4. Limited customer liability. A customer shall be liable for the loss occurring due to unauthorised transactions where the loss is due to negligence by the customer, such as where the customer has shared the payment credentials. In cases where the responsibility for the unauthorised transaction lies neither with the bank nor with the customer, but lies elsewhere in the system, and there is a delay (of four to seven working days after receiving the communication from the bank) on the part of the customer in notifying the bank of such a transaction, the per-transaction liability of the customer shall be limited to the transaction value or the amount mentioned in the schedule (currently capped at INR 25,000 for amounts above INR 10,000 in basic savings deposit accounts), whichever is lower.

Para 5. Reversal timeline. On being notified by the customer, the bank shall credit (shadow reversal) the amount involved in the unauthorised electronic transaction to the customer's account within ten working days from the date of such notification by the customer, without waiting for settlement of the insurance claim, if any. Banks may also at their discretion decide to waive off any customer liability in case of unauthorised electronic banking transactions even in cases of customer negligence.$$
),
(
    'RBI/2019-20/87-DPSS',
    'Master Direction on Digital Payment Security Controls',
    'https://www.rbi.org.in/Scripts/NotificationUser.aspx?Id=12032',
    '2021-02-18',
$$Para 1. Applicability. These directions apply to all scheduled commercial banks (excluding regional rural banks), small finance banks, payment banks and credit card issuing non-banking financial companies offering digital payment products and services to customers, with respect to the governance, security and operational risk associated with such products.

Para 2. UPI dispute handling. For Unified Payments Interface transactions, the customer's bank must initiate the chargeback (TCC / RET) cycle within T+1 calendar days of customer dispute receipt. The acquiring bank is required to respond within T+3 calendar days. Where the beneficiary bank cannot trace credit, the funds shall be returned to the remitter within T+3 calendar days. The Reference Number (RRN) generated at transaction initiation is the sole canonical identifier for the dispute throughout its lifecycle.

Para 3. NEFT and IMPS traces. For NEFT credit not received by the beneficiary, the originating bank shall initiate a NEFT-1 message to the beneficiary bank within T+1 working days. For IMPS dispute, the originating bank shall initiate the dispute through the NPCI Dispute Management System within T+1 calendar days. Credit reversal where the beneficiary cannot be traced is mandated within T+5 calendar days.

Para 4. Multi-factor authentication. All digital payment transactions must employ a minimum of two-factor authentication, of which at least one factor shall be dynamic (e.g. OTP, biometric, in-app PIN over a secured channel). Static credentials alone (e.g. card number with CVV) are not considered compliant for high-risk transactions.

Para 5. Customer grievance redress timelines. Banks shall ensure that customer grievances pertaining to digital payment transactions are acknowledged within one working day of receipt and resolved within seven working days for non-fraud disputes and within ninety days for fraud-related disputes, in alignment with the Reserve Bank — Integrated Ombudsman Scheme.$$
),
(
    'RBI/2015-16/42-DBR',
    'Master Circular on Customer Service in Banks',
    'https://www.rbi.org.in/Scripts/BS_ViewMasCirculardetails.aspx?id=9862',
    '2015-07-01',
$$Para 1. Charter of Customer Rights. Every bank customer is entitled to: (a) fair treatment; (b) transparency, fair and honest dealing; (c) suitability of products offered; (d) privacy of personal information; (e) grievance redress and compensation. These five rights are non-negotiable and form the basis of the bank's customer service framework.

Para 2. Grievance acknowledgement. All complaints received through any channel — branch, contact centre, postal mail, email, internet banking, mobile app, social media, RBI CMS portal — must be acknowledged with a unique reference number within one working day. The acknowledgement shall state the expected resolution date and the escalation matrix.

Para 3. Time-bound resolution. Banks shall endeavour to resolve customer complaints within 30 days from the date of receipt. Where the resolution is delayed beyond 30 days, the customer shall be informed of the reasons for the delay, the action being taken, and the revised expected resolution date.

Para 4. Compensation for delayed resolution. For delayed resolution of failed transaction disputes (UPI / IMPS / NEFT / RTGS / card / ATM), banks shall credit auto-compensation to the customer at the rate prescribed under the Harmonisation of Turn Around Time and Customer Compensation framework, without the customer needing to claim it.

Para 5. Escalation matrix. Each bank shall publish on its website an escalation matrix with at least three levels: branch / contact centre, regional grievance redressal officer, Principal Nodal Officer. The Internal Ombudsman pass under the Reserve Bank — Integrated Ombudsman Scheme is mandatory before the customer can approach the Banking Ombudsman.$$
),
(
    'RBI/2016-17/45-DBR',
    'Master Direction — Know Your Customer (KYC) Direction',
    'https://www.rbi.org.in/Scripts/BS_ViewMasDirections.aspx?id=11566',
    '2016-02-25',
$$Para 1. Scope. This Master Direction applies to every regulated entity for customer identification, due diligence, and periodic update of records for individual and non-individual customers.

Para 2. Customer due diligence (CDD) tiers. Three tiers apply by risk classification — Simplified CDD for low-risk customers using Officially Valid Documents (OVD), Standard CDD for medium risk, and Enhanced CDD for high-risk customers including Politically Exposed Persons (PEP), with mandatory senior-management approval before onboarding or continuation.

Para 3. Periodic update of KYC. KYC records of customers shall be updated periodically as follows: once every two years for high-risk customers, once every eight years for medium-risk, and once every ten years for low-risk. Where the customer's address or other key details change, an updated record shall be obtained at the earliest opportunity.

Para 4. Video-based Customer Identification Process (V-CIP). Banks may carry out a video-based customer identification process subject to the safeguards in this Direction. The V-CIP session shall be recorded, with the customer's consent, and stored under bank custody for the period required under records retention guidelines.

Para 5. Restrictions on operations of accounts not KYC-compliant. Where the customer fails to comply with the bank's KYC requirements, the bank may impose 'partial freezing' as a measure of last resort, in accordance with the procedure laid down in this Direction. Outright closure of accounts on KYC grounds is permitted only after a partial freeze has been in force for the prescribed period.$$
),
(
    'RBI/2021-22/118-CEPD',
    'Reserve Bank — Integrated Ombudsman Scheme 2021 (RB-IOS)',
    'https://www.rbi.org.in/Scripts/BS_NotificationViewerEMS.aspx?Id=11874',
    '2021-11-12',
$$Para 1. Scope. The Reserve Bank — Integrated Ombudsman Scheme 2021 covers all complaints filed against a Regulated Entity in respect of any deficiency in service.

Para 2. When the customer may approach the Ombudsman. A complaint may be filed with the Ombudsman after the customer has made a written representation to the Regulated Entity, and either (a) the complaint is wholly or partly rejected by the Regulated Entity and the customer is not satisfied with the reply, or (b) the complaint is not replied to within a period of thirty days after the Regulated Entity received the complaint.

Para 3. Internal Ombudsman pass. Every Regulated Entity covered by the scheme shall ensure that a complaint, where the bank's intended response is wholly or partly rejection, is reviewed by the Internal Ombudsman before the response is communicated to the complainant. The Internal Ombudsman's review shall be independent and binding to the extent that, if the Internal Ombudsman disagrees with the bank's stance, the bank shall not communicate its earlier response to the complainant without the Internal Ombudsman's written endorsement.

Para 4. Annexure-A reply format. Where a complaint has gone through the Internal Ombudsman pass and the bank's final response (whether full acceptance, partial acceptance, or rejection) is communicated to the complainant, the response shall be in the Annexure-A format prescribed under this scheme. The Annexure-A shall include: complaint identifier, date of receipt, bank's findings, action taken, customer's right to approach the Banking Ombudsman within thirty days, and the Internal Ombudsman's review reference.

Para 5. Awards by the Ombudsman. The Ombudsman may, after providing the parties a reasonable opportunity to be heard, pass an Award directing the Regulated Entity to pay compensation including (a) the amount necessary to set right the deficiency, and (b) compensation for mental agony and harassment not exceeding INR 1,00,000, in addition to the amount in (a). Awards become binding on the Regulated Entity on acceptance by the complainant in writing.$$
),
(
    'RBI/2019-20/67-CEPD',
    'Harmonisation of Turn Around Time and Customer Compensation for Failed Transactions',
    'https://www.rbi.org.in/Scripts/NotificationUser.aspx?Id=11693',
    '2019-09-20',
$$Para 1. Scope. This framework applies to authorised payment systems including UPI, IMPS, NEFT, RTGS, card transactions (debit / credit), Aadhaar-enabled payment systems (AePS), prepaid payment instruments, and ATM cash withdrawal.

Para 2. UPI failed transactions. Where the beneficiary's account is not credited but the customer's account is debited (transaction debited from remitter but not credited to beneficiary), the auto-reversal shall be completed by T+1 day. If the credit is not effected by T+1, customer compensation of INR 100 per day shall accrue from T+1 till the date of credit.

Para 3. IMPS failed transactions. For IMPS, the customer's account shall be re-credited within T+1 day if the beneficiary is not credited. Delay beyond T+1 attracts customer compensation of INR 100 per day.

Para 4. ATM cash withdrawal failed. For an ATM cash withdrawal where the customer's account is debited but cash is not dispensed, the auto-reversal of the failed transaction shall be completed within T+5 days. Failure to reverse within T+5 days attracts compensation of INR 100 per day, payable to the customer without a claim being lodged.

Para 5. Card transactions. For point-of-sale and e-commerce card transactions where the customer's account is debited but charge-slip / receipt is not generated, the acquiring bank shall reverse the transaction within T+5 days. The compensation framework applies similarly to delayed reversals.$$
),
(
    'RBI/2014-15/72-DBOD',
    'Internal Ombudsman Scheme for Banks',
    'https://www.rbi.org.in/Scripts/NotificationUser.aspx?Id=9264',
    '2018-09-03',
$$Para 1. Constitution. All scheduled commercial banks having more than ten banking outlets in India, excluding regional rural banks, shall appoint an Internal Ombudsman.

Para 2. Independence. The Internal Ombudsman shall not be a serving employee of the bank or a person related to the bank, and shall function independently of the bank's grievance redressal machinery. The bank shall provide secretariat, infrastructure, and access to records necessary for the Internal Ombudsman to perform the function.

Para 3. Scope of review. The Internal Ombudsman shall examine all complaints received by the bank that the bank intends to reject wholly or partly. Complaints that are fully accepted and resolved in the customer's favour need not be referred to the Internal Ombudsman.

Para 4. Disagreement procedure. Where the Internal Ombudsman disagrees with the bank's intended response, the bank shall not communicate its decision to the complainant without the express written endorsement of the Internal Ombudsman, recording the reasons for the disagreement and the manner of its resolution.

Para 5. Reporting. The Internal Ombudsman shall submit a quarterly report to the Customer Service Committee of the Board summarising complaints reviewed, decisions, and trends. An annual report shall be placed before the Board.$$
),
(
    'RBI/2016-17/121-DBR',
    'Master Direction — Know Your Customer (KYC) Direction, 2016',
    'https://www.rbi.org.in/Scripts/NotificationUser.aspx?Id=11566',
    '2016-02-25',
$$Para 1. Customer due diligence. Banks shall undertake customer due diligence (CDD) measures while commencing an account-based relationship and on a risk-sensitive basis throughout the relationship. CDD shall include identification of the customer, verification of identity using independent source documents, and obtaining beneficial ownership information for non-individual customers.

Para 2. Periodic updation. The periodicity of KYC updation shall be once every two years for high-risk customers, once every eight years for medium-risk, and once every ten years for low-risk. Banks shall not insist on physical presence for periodic updation where there is no change to KYC information; a self-declaration is sufficient.

Para 3. Account freeze for non-compliance. Where the customer fails to submit KYC update within the specified timeframe and reminders have been issued through at least two channels, the bank may impose partial freeze — debits restricted, credits permitted — before proceeding to full freeze. Re-activation upon submission shall be effected within one working day.

Para 4. Customer rights. The customer has the right to receive a written explanation for any account freeze, the specific documents pending, and the channels to resubmit. Branch staff shall not refuse cash withdrawal of the customer's own funds without a documented compliance rationale.$$
),
(
    'RBI/2020-21/74-DPSS',
    'Tokenisation — Card Transactions',
    'https://www.rbi.org.in/Scripts/NotificationUser.aspx?Id=12159',
    '2021-03-31',
$$Para 1. Scope. This circular applies to all card-on-file (CoF) tokenisation by card networks and card issuers. The actual card number (PAN) and card verification value (CVV) shall not be stored by merchants from 2022-07-01 onwards; only the network-issued token may be stored.

Para 2. Customer consent. Tokenisation is permitted only with the express consent of the cardholder, captured through an additional factor of authentication. The cardholder may revoke consent at any time; the issuer shall delete the token within one working day of revocation.

Para 3. Failed-token transactions. Where a transaction is declined due to a corrupted or revoked token, the issuer shall present clear customer messaging naming the token as the cause; the merchant may not retry with the actual card number unless the cardholder re-enters it. Refunds for failed transactions follow the existing Master Direction on Digital Payment Security Controls.$$
),
(
    'RBI/2018-19/200-DPSS',
    'Harmonisation of Turnaround Time (TAT) and Customer Compensation for Failed Transactions',
    'https://www.rbi.org.in/Scripts/NotificationUser.aspx?Id=11693',
    '2019-09-20',
$$Para 1. Applicability. These directions specify the turnaround times for resolution of customer-reported failed transactions on UPI, IMPS, AePS, ABPS, NACH, NEFT, ATM, point-of-sale, e-commerce card and BBPS, and the framework for automatic compensation to the customer for breach of the TAT.

Para 2. UPI failed transactions. For a UPI transaction where the customer's account is debited but the beneficiary is not credited, the auto-reversal shall be completed by T+1 day. Failure to reverse within T+1 day attracts compensation of INR 100 per day of delay, credited suo motu to the customer's account.

Para 3. IMPS failed transactions. For IMPS, the customer's account shall be re-credited within T+1 day if the beneficiary is not credited. Delay beyond T+1 attracts customer compensation of INR 100 per day. The customer is not required to lodge a claim — the compensation is automatic.

Para 4. ATM cash withdrawal failed. For an ATM cash withdrawal where the customer's account is debited but cash is not dispensed, the auto-reversal of the failed transaction shall be completed within T+5 days. Failure to reverse within T+5 days attracts compensation of INR 100 per day, payable to the customer without a claim being lodged.

Para 5. Card transactions. For point-of-sale and e-commerce card transactions where the customer's account is debited but charge-slip / receipt is not generated, the acquiring bank shall reverse the transaction within T+5 days. The compensation framework applies similarly to delayed reversals.

Para 6. NACH e-mandate failures. For NACH e-mandate debits failed at the destination bank due to insufficient balance or revoked mandate, the originating bank shall communicate the failure reason to the customer within T+1 day via SMS or email. Repeated failure shall trigger automatic mandate suspension.$$
),
(
    'RBI/2021-22/103-DPSS',
    'Customer Liability — Card-Not-Present Transactions',
    'https://www.rbi.org.in/Scripts/NotificationUser.aspx?Id=12182',
    '2021-09-15',
$$Para 1. Two-factor authentication. All card-not-present transactions (e-commerce, recurring online payments, telephonic order) on debit and credit cards issued in India shall be authenticated through an additional factor of authentication (AFA) — typically an OTP, biometric, or device-based step-up.

Para 2. Customer liability for unauthorised CNP. The customer shall have zero liability if the unauthorised transaction is reported within three working days of receipt of the bank's communication. The bank shall provisionally credit (shadow reversal) the disputed amount within ten working days, pending investigation outcome.

Para 3. Recurring mandates. For card-based recurring payments above INR 15,000, a pre-debit notification shall be sent to the cardholder at least 24 hours before the debit, including the merchant name, the amount, and an opt-out link. Mandates shall be limited to two years; renewal requires fresh AFA.$$
),
(
    'RBI/2015-16/271-DBR',
    'Customer Service in Banks — Branch and Locker Operations',
    'https://www.rbi.org.in/Scripts/NotificationUser.aspx?Id=10084',
    '2016-01-21',
$$Para 1. Branch service standards. Every branch shall display, in the customer area, the timings, the names and roles of branch officers, the grievance redressal escalation matrix, and the toll-free customer-care number. The standing instructions for cash deposit / withdrawal counters shall be posted in the local language and English.

Para 2. Safe-deposit lockers. The bank shall maintain a register of locker access, signed by the customer on each visit. The bank's liability for loss of locker contents due to bank negligence or fire, theft, building collapse or fraud by bank employees is capped at one hundred times the prevailing annual rent of the locker. No liability arises for force majeure or for sole-customer-negligence events.

Para 3. Locker break-open. Where rent is unpaid for two years, or where the bank reasonably believes contents are perishable or pose a security risk, the bank may break open the locker only after thirty days' written notice to the customer, in the presence of two independent witnesses, and shall video-record the proceedings. Contents shall be inventorised and held in safe custody until claimed.

Para 4. Pass-book and statement. Customers using non-statement-style savings accounts have the right to a passbook free of cost, updated on every branch visit. Banks shall not refuse passbook updation on grounds of digital-channel availability alone.$$
),
(
    'RBI/2017-18/198-FED',
    'Master Direction — NRE / NRO / FCNR(B) Accounts',
    'https://www.rbi.org.in/Scripts/NotificationUser.aspx?Id=11038',
    '2018-01-04',
$$Para 1. Eligibility. NRE rupee, NRO rupee, and FCNR(B) foreign-currency accounts may be opened only for persons of Indian origin or non-resident Indians, with KYC verification including a copy of the valid passport, visa or residency proof, and overseas address proof. Initial deposit may be by inward remittance, transfer from another NRE account, or specified rupee sources for NRO.

Para 2. Repatriation. Balances in NRE accounts and the proceeds of FCNR(B) deposits are freely repatriable. NRO balances are repatriable up to USD 1 million per financial year subject to documentation and CA certification.

Para 3. Account conversion. On change of residential status from non-resident to resident, the NRE / FCNR(B) accounts shall be re-designated as resident accounts on or before the next renewal date. The bank shall communicate the conversion timeline within thirty days of the customer notifying the change.$$
),
(
    'RBI/2019-20/123-CO',
    'Customer Service in Banks — Internet and Mobile Banking',
    'https://www.rbi.org.in/Scripts/NotificationUser.aspx?Id=11801',
    '2020-02-06',
$$Para 1. Login security. Mobile banking applications and internet banking portals shall implement multi-factor authentication for first-time login and for any high-value or out-of-pattern transaction. The bank shall maintain device-fingerprint records and present a session-history listing on demand to the customer.

Para 2. Failed-login lockout. After five consecutive failed login attempts within a thirty-minute window, the bank shall lock the channel and require re-verification through an alternate factor (typically OTP to the registered mobile). The unlock shall be effected within one working day of customer notification.

Para 3. Phishing and account compromise. The customer shall be advised, through a prominent in-app message and through the periodic SMS, to never share OTP / PIN / CVV with bank staff. The bank shall not call the customer asking for these credentials. Where a customer is duped by phishing into authorising a transfer to a third-party VPA, customer liability under unauthorised electronic transactions does not arise unless the bank can demonstrate gross negligence on the customer's part.$$
),
(
    'RBI/2022-23/24-DOR',
    'Cybersecurity Framework in Banks',
    'https://www.rbi.org.in/Scripts/NotificationUser.aspx?Id=12245',
    '2022-04-15',
$$Para 1. Incident reporting. Banks shall report all cybersecurity incidents — including phishing campaigns targeted at customers, account-takeover fraud, ATM-skimming, and ransomware attacks on bank infrastructure — to the RBI Cyber Security and Information Technology Examination Cell within six hours of detection.

Para 2. Customer reporting channel. Banks shall provide a dedicated 24x7 channel — phone + chat + in-app button — for customers to report suspected fraud. The first response shall be within 30 minutes, with provisional fund freeze on the suspected unauthorised transfer initiated within one hour of the customer's report.

Para 3. Customer education. Banks shall conduct quarterly customer-education campaigns on common fraud vectors — phishing, vishing, SIM swap, fake KYC calls, OTP sharing — through SMS, email, in-app and ATM-screen messaging. Records of campaign reach shall be available for RBI inspection.$$
),
(
    'RBI/2020-21/77-DOR',
    'Resolution Framework for Customer Complaints under the RBI Integrated Ombudsman Scheme 2021',
    'https://www.rbi.org.in/Scripts/NotificationUser.aspx?Id=12166',
    '2021-11-12',
$$Para 1. Coverage. The RBI Integrated Ombudsman Scheme (RB-IOS) 2021 covers complaints against scheduled commercial banks, regional rural banks, urban cooperative banks with deposits of INR 50 crore or more, all NBFCs covered under the earlier NBFC Ombudsman Scheme, and all non-bank issuers of prepaid payment instruments.

Para 2. Internal resolution period. The customer must first approach the bank's grievance redressal mechanism. The bank has thirty days from receipt of the complaint to provide a final response. The complaint is deemed escalable to the Ombudsman only after this period or upon receipt of a final reply that the customer disputes.

Para 3. Annexure-A. Banks shall, on issuing the final response — whether resolving wholly, partly, or rejecting — provide the customer with the Annexure-A form summarising the complaint, the bank's response, the rationale, the supporting circulars cited, and the customer's onward rights to the Ombudsman. The bank shall retain a copy of the issued Annexure-A in the audit-chained complaint record.

Para 4. Customer rights. Filing a complaint with the Ombudsman is free of cost. The Ombudsman may direct the bank to pay compensation of up to INR 20 lakh for the deficiency, plus up to INR 1 lakh for mental anguish and harassment. The order is binding on the bank.

Para 5. Reporting. The bank shall submit a quarterly report to the RBI's Consumer Education and Protection Department disclosing the number of complaints received, the categories, the resolution time distribution, the count escalated to the Internal Ombudsman, and the count escalated to the RBI Ombudsman.$$
),
(
    'RBI/2018-19/24-DBR',
    'Master Direction — Reserve Bank of India (Lending to MSME Sector) Directions',
    'https://www.rbi.org.in/Scripts/NotificationUser.aspx?Id=11328',
    '2017-07-24',
$$Para 1. Definition. The Micro, Small and Medium Enterprises Development Act, 2006 classifies enterprises by investment in plant + machinery and annual turnover. Banks shall classify advances accordingly and report MSME exposure separately in their priority-sector returns.

Para 2. Loan rejection. Where a bank rejects an MSME loan application, the bank shall communicate the rejection in writing to the applicant within thirty days, citing specific reasons and the channels for grievance redressal. The bank shall not insist on collateral for loans up to INR 10 lakh.

Para 3. Restructuring. MSME advances facing temporary financial stress may be restructured under the framework specified by the RBI. The bank shall implement an exit-from-NPA path for restructured accounts that meet the post-restructuring servicing terms.$$
)
ON CONFLICT (circular_no) DO NOTHING;
