USE [sewingiot];
GO
-- Fase A: master operator = dbo.employee (jangan buat Zigbee_Operator).
-- Pastikan rfid_no terisi 10 digit, sama dengan yang dikirim alat.
-- Contoh uji yang sudah dipakai:
--   nik=92200244, name=REXY FAIZAL, rfid_no=0003829718

-- UPDATE dbo.employee
-- SET rfid_no = '0003829718'
-- WHERE nik = '92200244';

SELECT nik, name, branchdetail, bagian, rfid_no
  FROM dbo.employee
 WHERE rfid_no IS NOT NULL AND LTRIM(RTRIM(rfid_no)) <> ''
 ORDER BY branchdetail, name;
GO
