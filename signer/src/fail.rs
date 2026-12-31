//! 무엇이 잘못되었는지를 무브박스가 알아듣는 갈래로 바꾼다.

use isideload::SideloadError;
use rootcause::Report;
use serde::Serialize;

#[derive(Serialize, Debug, Clone)]
pub struct Fail {
    /// login 다시 로그인해야 함, password 계정이나 암호가 틀림, locked 계정이 잠김, computer 이 PC 를 받아 주지 않음, team 다른 계정으로 넣은 앱,
    /// certs 서명 인증서 자리가 없음, apps 7일에 넣을 수 있는 앱 수를 넘음, banned 애플이 이 계정의 앱을 막음, unlock 아이폰이 잠겨 있음, trust 아이폰이 이 PC 를 신뢰하지 않음, phone 아이폰, net 인터넷, stop 그만둠, apple 그 밖에 애플이 거절함, other
    pub kind: &'static str,
    /// Apple 이 준 번호
    pub code: i64,
    /// 기록에 적을 까닭. 화면에는 보이지 않는다
    pub text: String,
}

impl Fail {
    pub fn new(kind: &'static str, text: impl Into<String>) -> Self {
        Fail { kind, code: 0, text: text.into() }
    }
}

pub type Done<T> = Result<T, Fail>;

/// 앱을 막은 계정이라는 iOS 의 두 가지 번호. 16진수로도, 부호 있는 수나 없는 수로도 나온다.
fn banned(text: &str) -> bool {
    let t = text.to_lowercase();
    ["0xe8008024", "0xe8008018", "3892346916", "3892346904", "-402620380", "-402620392", "profile is banned", "identity used to sign the executable is no longer valid"].iter().any(|w| t.contains(w))
}

/// 아이폰이 한 말의 갈래
pub fn phone(text: &str) -> &'static str {
    let has = |w: &[&str]| w.iter().any(|w| text.contains(w));
    if banned(text) {
        "banned"
    } else if has(&["DeviceLocked", "PasswordProtected", "EscrowLocked"]) {
        "unlock"
    } else if has(&["InvalidHostID", "InvalidPairRecord", "PairingDialogResponsePending", "UserDeniedPairing"]) {
        "trust"
    } else {
        "phone"
    }
}

impl From<Report> for Fail {
    fn from(r: Report) -> Self {
        let (mut kind, mut code, mut text) = ("other", 0, String::new());
        for n in r.iter_reports() {
            let line = n.format_current_context().to_string();
            let line = line.lines().next().unwrap_or("").trim().to_string();
            if !line.is_empty() && !text.contains(&line) {
                if !text.is_empty() {
                    text.push_str(" < ");
                }
                text.push_str(&line);
            }
            if let Some(f) = n.downcast_current_context::<Mark>() {
                kind = f.0;
            } else if let Some(e) = n.downcast_current_context::<SideloadError>() {
                (kind, code) = match e {
                    SideloadError::AuthWithMessage(c, _) => (auth(*c), *c),
                    SideloadError::DeveloperError(c, m) => (developer(*c, m), *c),
                    SideloadError::IdeviceError(e) => (phone(&format!("{e} {e:?}")), 0),
                    _ => ("other", 0),
                };
                if let SideloadError::IdeviceError(e) = e {
                    text.push_str(&format!(" ({e:?})"));
                }
            } else if kind == "other" && n.current_context_type_name().contains("reqwest") {
                kind = if line.contains("401") { "login" } else { "net" };
            } else if kind == "other" && (line.starts_with("Not enough available app IDs") || line.contains("provisioning socket") || line.contains("anisette headers")) {
                kind = if line.starts_with("Not enough") { "apps" } else { "net" };
            }
        }
        if kind == "other" && banned(&text) {
            kind = "banned";
        }
        Fail { kind, code, text: text.chars().take(900).collect() }
    }
}

/// 라이브러리 안을 지나 밖으로 나올 때까지 갈래를 잃지 않게 하는 표
#[derive(Debug, Clone, Copy)]
pub struct Mark(pub &'static str);

impl std::fmt::Display for Mark {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(f, "{}", self.0)
    }
}
impl std::error::Error for Mark {}

fn auth(code: i64) -> &'static str {
    match code {
        -20101 | -22406 | -20970 | -20751 | -80002 => "password",
        -20209 | -20283 => "locked",
        -29004 | -22410 | -45061 => "computer",
        -21669 => "code",
        _ => "apple",
    }
}

fn developer(code: i64, text: &str) -> &'static str {
    match code {
        1100 => "login",
        7460 => "certs",
        9120 | 9401 | 9412 => "apps",
        _ if text.contains("session has expired") => "login",
        _ => "apple",
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use rootcause::prelude::*;

    #[test]
    fn kinds() {
        let r: Report = report!(SideloadError::AuthWithMessage(-20101, "Your Apple ID or password is incorrect.".into())).context("GrandSlam error").context("Failed to log in to Apple ID").into_dynamic();
        let f = Fail::from(r);
        assert_eq!((f.kind, f.code), ("password", -20101));
        assert!(f.text.starts_with("Failed to log in to Apple ID < GrandSlam error"), "{}", f.text);
        let r: Report = report!(SideloadError::DeveloperError(1100, "Your session has expired. Please log in.".into())).context("x").into_dynamic();
        assert_eq!(Fail::from(r).kind, "login");
        let e = idevice::IdeviceError::ApplicationVerificationFailed("Failed to verify code signature of /x : 0xe8008024 (The provisioning profile is banned.)".into());
        assert_eq!(Fail::from(report!(SideloadError::IdeviceError(e)).into_dynamic()).kind, "banned");
        assert_eq!(Fail::from(report!(SideloadError::IdeviceError(idevice::IdeviceError::DeviceLocked)).into_dynamic()).kind, "unlock");
        assert_eq!(Fail::from(report!(SideloadError::IdeviceError(idevice::IdeviceError::DeviceNotFound)).into_dynamic()).kind, "phone");
        assert_eq!(phone("UnknownErrorType(\"PasswordProtected\")"), "unlock");
        let r: Report = report!(Mark("login")).context("Failed to get anisette headers").into_dynamic();
        assert_eq!(Fail::from(r).kind, "login");
    }
}
