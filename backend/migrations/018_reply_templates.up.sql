-- Resolution template / macro library (PS: "suggest resolution templates").
CREATE TABLE IF NOT EXISTS reply_templates (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    title       VARCHAR(120) NOT NULL UNIQUE,
    category    VARCHAR(40),
    language    VARCHAR(8) NOT NULL DEFAULT 'en-IN',
    body        TEXT NOT NULL,
    active      BOOLEAN NOT NULL DEFAULT TRUE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Seed a starter set so the picker is non-empty on a fresh stack.
INSERT INTO reply_templates (title, category, body) VALUES
('Acknowledge & investigating', NULL,
 'Dear Customer, thank you for reaching out. We have registered your complaint and our team is actively investigating the matter. We will update you with a resolution shortly. We regret the inconvenience caused. — Union Bank of India'),
('Request more information', NULL,
 'Dear Customer, to investigate your complaint effectively we need a few more details: [transaction reference number, date, and amount]. Kindly share these and we will resolve the matter promptly. — Union Bank of India'),
('Resolution & closure', NULL,
 'Dear Customer, we are pleased to inform you that your complaint has been resolved. [Briefly describe the resolution and any compensation applied.] If you have further concerns you may reopen this complaint within 30 days. Thank you for banking with us. — Union Bank of India'),
('UPI/IMPS failed — reversal in progress', 'upi_dispute',
 'Dear Customer, we have verified the failed transaction you reported. As per RBI''s harmonised turnaround-time framework, the amount is being reversed to your account. If the credit is delayed beyond the stipulated period, eligible compensation will be credited automatically. — Union Bank of India'),
('ATM cash not dispensed — reversal initiated', 'atm_dispute',
 'Dear Customer, our records confirm the ATM transaction where cash was not dispensed. The amount is being reversed to your account within the RBI-stipulated timeline, with compensation if the reversal is delayed. We regret the inconvenience. — Union Bank of India'),
('Unauthorised card transaction — blocked & chargeback', 'card_dispute',
 'Dear Customer, we have blocked the affected card and raised a chargeback for the disputed transaction. Under RBI''s customer-protection framework, your liability for unauthorised electronic transactions reported promptly is limited. We will keep you informed of the chargeback outcome. — Union Bank of India'),
('KYC update required', 'kyc_issue',
 'Dear Customer, to comply with RBI KYC norms we request you to complete your periodic KYC update. You may do this via our mobile app, internet banking, or any branch. Please complete it at the earliest to avoid any service restriction. — Union Bank of India')
ON CONFLICT (title) DO NOTHING;
