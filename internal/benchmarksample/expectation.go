package benchmarksample

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"grade-business/internal/filingcontract"
)

type finding struct {
	ID            string `json:"id"`
	RuleID        string `json:"rule_id"`
	CheckKey      string `json:"check_key,omitempty"`
	Severity      string `json:"severity"`
	MatchRuleOnly bool   `json:"match_rule_only,omitempty"`
	RequiresModel bool   `json:"requires_model,omitempty"`
	ModelPhase    string `json:"model_phase,omitempty"`
}

type expectation struct {
	MustHit    []finding `json:"must_hit"`
	MustNotHit []finding `json:"must_not_hit,omitempty"`
}

var errAssertion = errors.New("复核方向、规则、检查点或严重度无法生成安全的回归断言")

// expectedJSON 用途 仅将复核目标写为单条应报或禁报断言，不限制其他缺陷的数量。
// 参数 a 为当前样本的结构化复核结论。
// 返回值 评测器可读取的预期 JSON，或未通过白名单的错误。
func expectedJSON(a Assertion) ([]byte, error) {
	severity := map[string]string{"defect": "明确缺陷", "attention": "建议关注"}[a.Severity]
	item := finding{
		ID: a.Kind, RuleID: a.RuleID, CheckKey: a.CheckKey, Severity: severity,
		MatchRuleOnly: a.CheckKey == "", RequiresModel: a.RequiresModel,
	}
	if a.RequiresModel && (a.Quality || a.RuleID == "classification" || a.RuleID == "system_description") {
		item.ModelPhase = "quality"
	}
	if !item.valid() {
		return nil, errAssertion
	}
	switch a.Kind {
	case "ai_false_positive":
		return json.Marshal(expectation{MustHit: []finding{}, MustNotHit: []finding{item}})
	case "ai_false_negative":
		return json.Marshal(expectation{MustHit: []finding{item}})
	}
	return nil, errAssertion
}

// valid 用途 仅允许已知审核规则、质量类别和安全检查点，避免导出人工输入或证据文本。
// 参数 无，接收者为一条待写出的评测标注。
// 返回值 所有字段符合对外约束时为真。
func (f finding) valid() bool {
	known := filingcontract.HasRule(f.RuleID) || f.RuleID == "text" ||
		f.RuleID == "classification" || f.RuleID == "system_description"
	return known && (f.Severity == "明确缺陷" || f.Severity == "建议关注") &&
		(f.ModelPhase == "" || f.RequiresModel && f.ModelPhase == "quality") &&
		f.MatchRuleOnly == (f.CheckKey == "") &&
		(f.CheckKey == "" || filingcontract.HasRule(f.CheckKey) || slices.Contains(checkpoints, f.CheckKey))
}

// 允许导出的机器标识取自平台 filingAuditCheckpointLabels 及历史规则字段。
// 这是可公开值的白名单，新增检查点须先确认没有动态范围、原文或对象信息。
var checkpoints = strings.Fields(`
object_number report_object_number object_number_pair current_count total_count
object_count_relation filing_current_report_level filing_table_1_count filing_table_2_count
filing_table_3_count filing_table_4_count filing_table_5_count filing_table_6_count
filing_cover_system_name report_system_name report_system_name_consistency
report_conclusion_object_name filing_form_branch_parent_system filing_cover_unit_name
filing_unit_address filing_unit_postcode filing_unit_type_selection filing_industry_selection
filing_industry_other_remark filing_industry_identity report_unit_name report_unit_name_match
filing_form_branch_parent_unit filing_cover_dates filing_form_dates
report_classification_date report_commission_date form_report_classification_date
form_report_commission_date report_direct_supervisor responsibility_contact_name
filing_unit_lead_identity filing_unit_lead_responsibility filing_network_security_department
filing_data_security_department filing_network_security_contact filing_data_security_contact
report_construction_month report_builder report_operator report_security_department
report_classification_owner report_network_protection_duty report_data_protection_duty
report_duty_unit report_duty_division report_duty_consistency filing_cover_seal report_seal
filing_object_type filing_network_deploy_scope filing_network_nature
filing_form_branch_internet_source_ip filing_form_branch_internet_domain
filing_form_branch_internet_protocol_port report_physical_environment
report_network_structure report_network_boundary report_security_measures
report_equipment_deployment report_topology_scope topology_visual_zones topology_visual_links
topology_visual_nodes topology_visual_containment topology_visual_boundary
topology_visual_deployment topology_asset_identity topology_visual_wording
topology_asset_location topology_asset_count topology_vs_text_count report_technology_usage
form_report_technology_usage filing_form_branch_materials_applicability
cloud_certificate_applicability bigdata_certificate_applicability cloud_certificate_provided
bigdata_certificate_provided cloud_certificate_content bigdata_certificate_content
cloud_certificate_identity_pair bigdata_certificate_identity_pair filing_business_type
filing_business_description filing_form_branch_cross_province_quantity
filing_form_branch_cross_city_quantity report_business_boundary report_business_functions
report_service_audience report_business_scale report_interconnection
filing_interconnection_consistency report_system_data_call report_subsystem_consistency
report_subsystem_row report_system_service_scope report_system_service_audience
report_support_system_levels filing_business_grade filing_service_grade filing_final_grade
business_subject business_impact_subject business_degree business_impact_reason
business_report_grade business_data_grade_floor business_matrix business_matrix_labels
business_matrix_fill service_subject service_impact_subject service_degree
service_impact_reason service_report_grade service_matrix service_matrix_labels
service_matrix_fill report_two_component_grades report_actual_final_grade
report_final_grade_maximum report_final_grade_table compare_business_matrix_selection
compare_service_matrix_selection report_r02_heading_number compare_business_grade
compare_service_grade form_report_final_level filing_data_caption filing_data_name
filing_data_grade filing_data_category filing_form_branch_personal_selection
filing_form_branch_personal_count filing_data_volume filing_form_branch_monthly_growth
filing_data_sources filing_form_branch_other_data_source filing_storage_location
report_data_system_scope report_data_categories report_data_storage_location
report_data_responsibility report_data_classification final_protection_data_floor
report_data_exchange report_data_processing data_call_flow_consistency
report_business_data_volume report_business_data_category_pair filing_report_data_pair
filing_unit_name filing_unit_credit_code district_code filing_affiliation
filing_service_scope filing_service_audience filing_interconnection filing_internal_data_flow
filing_external_data_interaction filing_data_department filing_data_officer
filing_form_branch_cloud_adoption filing_form_branch_cloud_role
filing_form_branch_cloud_service_mode filing_form_branch_cloud_deployment_mode
filing_form_branch_mobile_adoption filing_form_branch_mobile_application
form_report_mobile_application filing_form_branch_mobile_wireless_channel
filing_form_branch_mobile_terminal filing_form_branch_iot_adoption
filing_form_branch_iot_perception filing_form_branch_iot_transmission
filing_form_branch_industrial_adoption filing_form_branch_industrial_function
filing_form_branch_industrial_components filing_form_branch_bigdata_adoption
filing_form_branch_bigdata_components filing_form_branch_bigdata_export
filing_form_branch_cloud_provider_customer_count
filing_form_branch_cloud_provider_infrastructure filing_form_branch_cloud_provider_location
filing_form_branch_cloud_customer_provider filing_form_branch_cloud_customer_platform
filing_form_branch_cloud_customer_level filing_form_branch_cloud_customer_number
filing_form_branch_cloud_customer_location
filing_form_branch_bigdata_platform_application_count
filing_form_branch_bigdata_platform_infrastructure
filing_form_branch_bigdata_platform_location filing_form_branch_bigdata_application_provider
filing_form_branch_bigdata_application_platform filing_form_branch_bigdata_application_level
filing_form_branch_bigdata_application_number filing_form_branch_grading_05_status
filing_form_branch_grading_05_attachment filing_form_branch_grading_06_status
filing_form_branch_grading_06_attachment filing_form_branch_grading_07_status
filing_form_branch_grading_08_name filing_form_branch_grading_09_status
filing_form_branch_grading_09_attachment filing_form_branch_materials_01_status
filing_form_branch_materials_01_attachment filing_form_branch_materials_02_status
filing_form_branch_materials_02_attachment filing_form_branch_materials_03_status
filing_form_branch_materials_03_attachment filing_form_branch_materials_04_status
filing_form_branch_materials_04_attachment filing_form_branch_materials_05_status
filing_form_branch_materials_05_attachment filing_form_branch_materials_06_status
filing_form_branch_materials_06_attachment core_object_name core_object_number
core_classifying_unit core_classification_date core_commission_date core_final_level
core_grade_formula core_signature_order report_cloud_platform_details system_name unit_name
address credit_code system credit filing_unit classification_responsibility_unit data_storage
cloud_adoption bigdata_adoption personal_impact_reason business_grade service_grade
final_level topology_ocr_labels deployment_storage
`)
